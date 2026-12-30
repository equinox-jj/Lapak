//go:build integration

package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/modules/order"
)

const shipment = `{"courier":" jne ","trackingNumber":"JNE123"}`

// paid orders everything in the cart and one more variant, and pays for it.
func (p payer) paid(variantID string, quantity int) openapi.Checkout {
	p.t.Helper()
	c := p.ordered(variantID, quantity)
	if _, event := p.started(c); p.report(event) != 200 {
		p.t.Fatal("the webhook failed")
	}

	return p.get(c.Id)
}

func (c *client) readOrder(w *httptest.ResponseRecorder) openapi.Order {
	c.t.Helper()
	c.expect(w, 200, "")

	var res openapi.OrderResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c *client) orders(w *httptest.ResponseRecorder) openapi.OrderPageResponse {
	c.t.Helper()
	c.expect(w, 200, "")

	var res openapi.OrderPageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res
}

func (b buyer) onOrder(method, path string) *httptest.ResponseRecorder {
	return b.send(method, "/v1/orders"+path, b.token, "{}")
}

// timeline lists the statuses and who made them.
func timeline(o openapi.Order) string {
	parts := make([]string, len(o.History))
	for i, change := range o.History {
		parts[i] = string(change.Status) + " " + string(change.By)
	}

	return strings.Join(parts, ", ")
}

// statusEvents lists what the outbox says about an order.
func (b buyer) statusEvents(orderID string) string {
	b.t.Helper()
	var list string
	err := b.pool.QueryRow(b.t.Context(), `SELECT COALESCE(string_agg(payload->>'status', ' ' ORDER BY id), '')
		FROM outbox_events WHERE topic = 'order.status_changed' AND payload->>'orderId' = $1`, orderID).Scan(&list)
	if err != nil {
		b.t.Fatal(err)
	}

	return list
}

func TestOrderFromPaymentToCompleted(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	clock := order.NewClock(p.pool, order.NewRepository(p.pool)) // the worker has it
	boot := seller.stocked("Boot", 1000, 5)
	id := p.paid(boot, 2).Orders[0].Id

	// The order keeps what was true at purchase time.
	seller.exec(`UPDATE products SET name = 'Renamed' WHERE store_id = $1::uuid`, seller.storeID)
	seller.exec(`UPDATE product_variants SET price = 9 WHERE id = $1::uuid`, boot)
	p.exec(`UPDATE addresses SET city = 'Renamed' WHERE id = $1::uuid`, p.addressID)

	o := p.readOrder(p.onOrder("GET", "/"+id))
	if o.Status != "paid" || len(o.Items) != 1 || o.Items[0].ProductName != "Boot" ||
		o.Items[0].UnitPrice.Amount != "1000" || o.Items[0].Total.Amount != "2000" || o.Items[0].Quantity != 2 ||
		o.ShippingAddress.City == "Renamed" || o.ShippingAddress.City == "" || o.Shipment != nil {
		t.Errorf("got %+v", o)
	}

	if o := seller.readOrder(seller.call("POST", "/orders/"+id+"/accept", "")); o.Status != "processing" {
		t.Errorf("got %+v", o)
	}

	o = seller.readOrder(seller.call("POST", "/orders/"+id+"/ship", shipment))
	if s := o.Shipment; o.Status != "shipped" || s == nil || s.Courier != "jne" || s.Service != "regular" ||
		s.TrackingNumber != "JNE123" || s.ShippedAt.IsZero() || s.DeliveredAt != nil {
		t.Errorf("got %+v", o)
	}

	o = p.readOrder(p.onOrder("POST", "/"+id+"/confirm-delivery"))
	if o.Status != "delivered" || o.Shipment.DeliveredAt == nil {
		t.Errorf("got %+v", o)
	}

	p.exec(`UPDATE shipments SET delivered_at = now() - interval '3 days' WHERE order_id = $1::uuid`, id)
	if err := clock.MoveDue(t.Context()); err != nil {
		t.Fatal(err)
	}

	want := "awaiting_payment buyer, paid system, processing store, shipped store, delivered buyer, completed system"
	if got := timeline(p.readOrder(p.onOrder("GET", "/"+id))); got != want {
		t.Errorf("got %s", got)
	}

	if got := p.statusEvents(id); got != "processing shipped delivered completed" {
		t.Errorf("events %q", got)
	}
}

// Every action is tried in every status (US-ORD-2).
func TestOrderTransitions(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	id := p.paid(seller.stocked("Boot", 1000, 5), 1).Orders[0].Id

	actions := map[string]func() *httptest.ResponseRecorder{
		"accept":  func() *httptest.ResponseRecorder { return seller.call("POST", "/orders/"+id+"/accept", "") },
		"ship":    func() *httptest.ResponseRecorder { return seller.call("POST", "/orders/"+id+"/ship", shipment) },
		"confirm": func() *httptest.ResponseRecorder { return p.onOrder("POST", "/"+id+"/confirm-delivery") },
		"cancel":  func() *httptest.ResponseRecorder { return p.onOrder("POST", "/"+id+"/cancel") },
	}
	allowed := map[string]string{
		"paid accept":       "processing",
		"paid cancel":       "cancelled",
		"processing ship":   "shipped",
		"processing cancel": "cancelled",
		"shipped confirm":   "delivered",
	}

	// The checkout is paid here, so cancelling is refused as well when the order
	// awaits payment.
	for _, from := range []string{
		"awaiting_payment", "paid", "processing", "shipped", "delivered", "completed", "cancelled",
	} {
		for name, act := range actions {
			p.exec(`DELETE FROM shipments WHERE order_id = $1::uuid`, id)
			p.exec(`UPDATE orders SET status = $2 WHERE id = $1::uuid`, id, from)

			w := act()
			if to := allowed[from+" "+name]; to == "" {
				t.Log(from, name)
				p.expect(w, 409, "INVALID_TRANSITION")
				if got := p.readOrder(p.onOrder("GET", "/"+id)).Status; string(got) != from {
					t.Errorf("%s %s: now %s", from, name, got)
				}
			} else if got := p.readOrder(w).Status; string(got) != to {
				t.Errorf("%s %s: got %s", from, name, got)
			}
		}
	}
}

func TestCancelPaidOrder(t *testing.T) {
	seller, seller2, p := newSellerClient(t), newSellerClient(t), newPayer(t)
	boot, lamp := seller.stocked("Boot", 1000, 5), seller2.stocked("Lamp", 30, 5)
	p.cart(p.set(lamp, 1))
	c := p.paid(boot, 2)

	mine, other := c.Orders[0], c.Orders[1]
	if mine.Store.Id != seller.storeID {
		mine, other = other, mine
	}

	p.expect(p.send("POST", "/v1/orders/"+mine.Id+"/cancel", p.token,
		`{"reason":"`+strings.Repeat("x", 501)+`"}`), 422, "VALIDATION_ERROR")

	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)

	codes := map[int]int{}
	for range 10 { // the money and the stock must come back only once
		wg.Go(func() {
			code := p.send("POST", "/v1/orders/"+mine.Id+"/cancel", p.token, `{"reason":" Wrong size "}`).Code
			mu.Lock()
			defer mu.Unlock()
			codes[code]++
		})
	}

	wg.Wait()

	if codes[200] != 1 || codes[409] != 9 {
		t.Errorf("got %v", codes)
	}

	o := p.readOrder(p.onOrder("GET", "/"+mine.Id))
	last := o.History[len(o.History)-1]
	if o.Status != "cancelled" || last.By != "buyer" || last.Note == nil || *last.Note != "Wrong size" {
		t.Errorf("got %+v", o)
	}

	if len(o.Refunds) != 1 || o.Refunds[0].Amount != mine.Total { // with shipping (BR-ORD-6)
		t.Errorf("refunds %+v, total %+v", o.Refunds, mine.Total)
	}

	if n := p.count(`SELECT count(*) FROM outbox_events e JOIN refunds r ON r.id::text = e.payload->>'refundId'
		WHERE e.topic = 'payment.refund_requested' AND r.order_id = $1::uuid`, mine.Id); n != 1 {
		t.Errorf("%d requests to refund", n)
	}

	if onHand, reserved := seller.levels(boot); onHand != 5 || reserved != 0 {
		t.Errorf("on hand %d, reserved %d", onHand, reserved)
	}

	if got := seller.movements(boot); !strings.HasSuffix(got, "-2 sale, 2 return") {
		t.Errorf("movements %s", got)
	}

	// The order of the other store goes on.
	if o := p.readOrder(p.onOrder("GET", "/"+other.Id)); o.Status != "paid" || len(o.Refunds) != 0 {
		t.Errorf("got %+v", o)
	}

	if onHand, _ := seller2.levels(lamp); onHand != 4 {
		t.Errorf("on hand %d", onHand)
	}
}

func TestCancelUnpaidOrderEndsTheCheckout(t *testing.T) {
	seller, seller2, b := newSellerClient(t), newSellerClient(t), newBuyer(t)
	boot, lamp := seller.stocked("Boot", 1000, 5), seller2.stocked("Lamp", 30, 5)
	b.cart(b.set(lamp, 1))
	c := b.ordered(boot, 2)

	o := b.readOrder(b.send("POST", "/v1/orders/"+c.Orders[0].Id+"/cancel", b.token, `{"reason":"Too slow"}`))
	if o.Status != "cancelled" || len(o.Refunds) != 0 {
		t.Errorf("got %+v", o)
	}

	b.checkEndedWith(c.Id, "cancelled", "Too slow", 2)
	if onHand, reserved := seller2.levels(lamp); onHand != 5 || reserved != 0 {
		t.Errorf("on hand %d, reserved %d", onHand, reserved)
	}
}

// Cancelling and accepting at once ends in one of them.
func TestCancelRacesWithAccept(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	boot := seller.stocked("Boot", 1000, 5)
	for range 5 {
		id := p.paid(boot, 1).Orders[0].Id
		before, _ := seller.levels(boot)

		var (
			wg               sync.WaitGroup
			cancelled, moved int
		)

		wg.Go(func() { cancelled = p.onOrder("POST", "/"+id+"/cancel").Code })
		wg.Go(func() { moved = seller.call("POST", "/orders/"+id+"/accept", "").Code })
		wg.Wait()

		// An accepted order can still be cancelled, so cancelling always works.
		if cancelled != 200 || moved != 200 && moved != 409 {
			t.Errorf("cancel %d, accept %d", cancelled, moved)
		}

		if after, _ := seller.levels(boot); after != before+1 {
			t.Errorf("on hand %d, then %d", before, after)
		}
	}
}

func TestOrdersOfOthersAreHidden(t *testing.T) {
	seller, seller2, p, other := newSellerClient(t), newSellerClient(t), newPayer(t), newBuyer(t)
	id := p.paid(seller.stocked("Boot", 1000, 5), 1).Orders[0].Id

	for _, path := range []string{"/" + id, "/x", "/" + uuid.NewString()} {
		other.expect(other.onOrder("GET", path), 404, "ORDER_NOT_FOUND")
		other.expect(other.onOrder("POST", path+"/cancel"), 404, "ORDER_NOT_FOUND")
		other.expect(other.onOrder("POST", path+"/confirm-delivery"), 404, "ORDER_NOT_FOUND")
		seller2.expect(seller2.call("GET", "/orders"+path, ""), 404, "ORDER_NOT_FOUND")
		seller2.expect(seller2.call("POST", "/orders"+path+"/accept", ""), 404, "ORDER_NOT_FOUND")
		seller2.expect(seller2.call("POST", "/orders"+path+"/ship", shipment), 404, "ORDER_NOT_FOUND")
	}

	if page := other.orders(other.onOrder("GET", "")); len(page.Data) != 0 {
		t.Errorf("got %+v", page)
	}

	if page := seller2.orders(seller2.call("GET", "/orders", "")); len(page.Data) != 0 {
		t.Errorf("got %+v", page)
	}
}

func TestOrderLists(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	boot := seller.stocked("Boot", 1000, 9)
	first, second := p.paid(boot, 1).Orders[0].Id, p.paid(boot, 2).Orders[0].Id
	unpaid := p.ordered(boot, 1).Orders[0].Id

	ids := func(page openapi.OrderPageResponse) string {
		var list []string
		for _, o := range page.Data {
			list = append(list, o.Id)
		}

		return strings.Join(list, " ")
	}

	all := p.orders(p.onOrder("GET", ""))
	if ids(all) != unpaid+" "+second+" "+first || all.Pagination.HasMore {
		t.Errorf("got %+v", all)
	}

	if o := all.Data[1]; o.ProductName != "Boot" || o.Units != 2 || o.ImageUrl == nil || o.RecipientName == "" ||
		o.Status != "paid" || o.Store.Id != seller.storeID || o.OrderNumber == "" {
		t.Errorf("got %+v", o)
	}

	page := p.orders(p.onOrder("GET", "?limit=2"))
	if ids(page) != unpaid+" "+second || !page.Pagination.HasMore || page.Pagination.NextCursor == nil {
		t.Fatalf("got %+v", page)
	}

	page = p.orders(p.onOrder("GET", "?limit=2&cursor="+*page.Pagination.NextCursor))
	if ids(page) != first || page.Pagination.HasMore {
		t.Errorf("got %+v", page)
	}

	if page := p.orders(p.onOrder("GET", "?status=awaiting_payment")); ids(page) != unpaid {
		t.Errorf("got %+v", page)
	}

	// The store does not see the unpaid order, not even after it was cancelled.
	seller.expect(seller.call("GET", "/orders/"+unpaid, ""), 404, "ORDER_NOT_FOUND")
	p.readOrder(p.onOrder("POST", "/"+unpaid+"/cancel"))
	if page := seller.orders(seller.call("GET", "/orders", "")); ids(page) != second+" "+first {
		t.Errorf("got %+v", page)
	}

	seller.readOrder(seller.call("POST", "/orders/"+first+"/accept", ""))
	if page := seller.orders(seller.call("GET", "/orders?status=processing&limit=1", "")); ids(page) != first {
		t.Errorf("got %+v", page)
	}

	for _, query := range []string{"?status=lost", "?cursor=x", "?limit=0", "?limit=101"} {
		p.expect(p.onOrder("GET", query), 422, "VALIDATION_ERROR")
		seller.expect(seller.call("GET", "/orders"+query, ""), 422, "VALIDATION_ERROR")
	}
}

func TestShipRefusals(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	id := p.paid(seller.stocked("Boot", 1000, 5), 1).Orders[0].Id
	seller.readOrder(seller.call("POST", "/orders/"+id+"/accept", ""))

	for _, body := range []string{
		`{}`,
		`{"courier":"jne","trackingNumber":" "}`,
		`{"courier":"` + strings.Repeat("x", 51) + `","trackingNumber":"1"}`,
	} {
		seller.expect(seller.call("POST", "/orders/"+id+"/ship", body), 422, "VALIDATION_ERROR")
	}

	seller.expect(seller.call("POST", "/orders/"+id+"/ship", "{"), 400, "BAD_REQUEST")
	o := seller.readOrder(seller.call("POST", "/orders/"+id+"/ship",
		`{"courier":"jne","service":"yes","trackingNumber":"1"}`))
	if o.Shipment == nil || o.Shipment.Service != "yes" {
		t.Errorf("got %+v", o.Shipment)
	}
}

func TestOrdersMoveByThemselves(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	clock := order.NewClock(p.pool, order.NewRepository(p.pool)) // the worker has it
	boot := seller.stocked("Boot", 1000, 9)

	// add makes an order that reached this status some days ago.
	add := func(status, days string) string {
		id := p.paid(boot, 1).Orders[0].Id
		p.exec(`UPDATE orders SET status = $2 WHERE id = $1::uuid`, id, status)
		p.exec(`INSERT INTO shipments (order_id, courier, shipped_at, delivered_at)
			SELECT $1::uuid, 'jne', now() - $2::interval, CASE WHEN $3 = 'delivered' THEN now() - $2::interval END`,
			id, days, status)
		return id
	}

	returned, refused := add("delivered", "4 days"), add("delivered", "4 days")
	want := map[string]string{
		add("shipped", "7 days"):            "delivered",
		add("shipped", "6 days 23 hours"):   "shipped",
		add("delivered", "3 days"):          "completed",
		add("delivered", "2 days 23 hours"): "delivered",
		add("processing", "30 days"):        "processing",
		returned:                            "delivered",
		refused:                             "completed",
	}

	for id, status := range map[string]string{returned: "requested", refused: "rejected"} {
		p.exec(`INSERT INTO return_requests (order_id, user_id, reason, status)
			SELECT $1::uuid, id, 'Broken', $2 FROM users WHERE email = $3`, id, status, p.email)
	}

	errs := make([]error, 4)

	var wg sync.WaitGroup
	for i := range errs { // several workers at once
		wg.Go(func() { errs[i] = clock.MoveDue(t.Context()) })
	}

	wg.Wait()

	for _, err := range errs {
		if err != nil {
			t.Error(err)
		}
	}

	for id, status := range want {
		o := p.readOrder(p.onOrder("GET", "/"+id))
		if string(o.Status) != status {
			t.Errorf("got %s, want %s", o.Status, status)
		}

		moved := 0
		for _, change := range o.History {
			if change.Status == "delivered" || change.Status == "completed" {
				moved++
			}
		}

		if moved > 1 {
			t.Errorf("moved %d times: %s", moved, timeline(o))
		}
	}
}
