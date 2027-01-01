//go:build integration

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/modules/checkout"
	"github.com/equinox-jj/Lapak/backend/internal/platform/idempotency"
)

// buyer is a shopper with a verified email and an address.
type buyer struct {
	shopper
	addressID string
}

func newBuyer(t *testing.T) buyer {
	t.Helper()
	s := newShopper(t)
	s.exec(`UPDATE users SET email_verified_at = now() WHERE email = $1`, s.email)
	return buyer{s, addressClient{s.client, s.token}.add("").Id}
}

func (b buyer) preview(extra string) *httptest.ResponseRecorder {
	return b.send("POST", "/v1/checkouts/preview", b.token, `{"addressId":"`+b.addressID+`"`+extra+`}`)
}

func (b buyer) quote(w *httptest.ResponseRecorder) openapi.CheckoutPreview {
	b.t.Helper()
	b.expect(w, 200, "")

	var res openapi.CheckoutPreviewResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		b.t.Fatal(err)
	}

	return res.Data
}

func TestPreviewCheckout(t *testing.T) {
	seller, seller2, b := newSellerClient(t), newSellerClient(t), newBuyer(t)
	seller.exec(`UPDATE stores SET name = 'A ' || name WHERE id = $1::uuid`, seller.storeID)
	seller.exec(`UPDATE stores SET name = 'B ' || name WHERE id = $1::uuid`, seller2.storeID)
	boot, lamp := seller.stocked("Boot", 1000, 5), seller2.stocked("Lamp", 30, 5)
	b.cart(b.set(boot, 2)) // 2 x 800 g
	b.cart(b.set(lamp, 1))

	// The total that the client sends is ignored.
	got := b.quote(b.preview(`,"total":{"amount":"1","currency":"IDR"}`))
	if got.Subtotal.Amount != "2030" || got.ShippingFee.Amount != "44000" || got.Total.Amount != "46030" ||
		len(got.Stores) != 2 {
		t.Fatalf("got %+v", got)
	}

	first := got.Stores[0]
	if first.Store.Id != seller.storeID || first.Subtotal.Amount != "2000" || first.ShippingFee.Amount != "26000" ||
		first.Total.Amount != "28000" || first.ShippingService != "regular" || len(first.ShippingOptions) != 2 ||
		first.ShippingOptions[1].Fee.Amount != "47000" {
		t.Errorf("got %+v", first)
	}

	if item := first.Items[0]; item.VariantId != boot || item.Quantity != 2 || item.Price.Amount != "1000" ||
		item.Total.Amount != "2000" || item.ProductName != "Boot" {
		t.Errorf("got %+v", item)
	}

	express := `,"shipping":[{"storeId":"` + seller2.storeID + `","service":"express"}],"voucherCode":" "`
	got = b.quote(b.preview(express))
	if got.Stores[0].ShippingService != "regular" || got.Stores[1].ShippingService != "express" ||
		got.ShippingFee.Amount != "58000" {
		t.Errorf("got %+v", got)
	}

	// The current price counts, not the one when the item was added.
	seller.variant(seller.call("PATCH", "/variants/"+boot, `{"price":{"amount":"700","currency":"IDR"}}`), 200)
	if got := b.quote(b.preview("")); got.Subtotal.Amount != "1430" {
		t.Errorf("got %+v", got.Subtotal)
	}

	if _, reserved := seller.levels(boot); reserved != 0 {
		t.Errorf("%d reserved", reserved)
	}
}

func TestPreviewRefusals(t *testing.T) {
	seller, b := newSellerClient(t), newBuyer(t)
	p := seller.publish("Boot", 1000)
	boot := p.Variants[0].Id
	seller.stock(boot, 5, 0)

	b.expect(b.preview(""), 409, "CONFLICT") // the cart is empty
	b.cart(b.set(boot, 3))

	choice := `{"storeId":"` + seller.storeID + `","service":"regular"}`
	for name, shipping := range map[string]string{
		"unknown service": strings.Replace(choice, "regular", "drone", 1),
		"twice":           choice + "," + choice,
		"other store":     strings.Replace(choice, seller.storeID, uuid.NewString(), 1),
		"no store":        `{"service":"regular"}`,
	} {
		t.Log(name)
		b.expect(b.preview(`,"shipping":[`+shipping+`]`), 422, "VALIDATION_ERROR")
	}

	b.expect(b.preview(`,"voucherCode":"HEMAT10"`), 422, "VOUCHER_INVALID")

	other := newBuyer(t)
	for id, want := range map[string]struct {
		status int
		code   string
	}{
		"":               {422, "VALIDATION_ERROR"},
		"x":              {404, "ADDRESS_NOT_FOUND"},
		other.addressID:  {404, "ADDRESS_NOT_FOUND"},
		uuid.NewString(): {404, "ADDRESS_NOT_FOUND"},
	} {
		b.expect(buyer{b.shopper, id}.preview(""), want.status, want.code)
	}

	seller.stock(boot, 5, 3)
	w := b.preview("")
	b.expect(w, 409, "INSUFFICIENT_STOCK")
	if !strings.Contains(w.Body.String(), "Only 2 of Boot") {
		t.Errorf("got %s", w.Body)
	}

	seller.product(seller.setProductStatus(p.Id, "archived"), 200)
	b.expect(b.preview(""), 409, "ITEM_UNAVAILABLE")
	seller.product(seller.setProductStatus(p.Id, "active"), 200)
	seller.stock(boot, 5, 0)

	// The buyer cannot have added this, but might own the store later.
	b.exec(`UPDATE stores SET owner_id = (SELECT id FROM users WHERE email = $1) WHERE id = $2::uuid`,
		b.email, seller.storeID)
	b.expect(b.preview(""), 409, "ITEM_UNAVAILABLE")

	b.exec(`UPDATE users SET email_verified_at = NULL WHERE email = $1`, b.email)
	b.expect(b.preview(""), 403, "EMAIL_NOT_VERIFIED")
	b.expect(b.send("POST", "/v1/checkouts/preview", "", "{}"), 401, "UNAUTHORIZED")
}

func (b buyer) order(key, extra string) *httptest.ResponseRecorder {
	return b.sendKeyed("POST", "/v1/checkouts", b.token, `{"addressId":"`+b.addressID+`"`+extra+`}`, key)
}

func (b buyer) checkout(w *httptest.ResponseRecorder, status int) openapi.Checkout {
	b.t.Helper()
	b.expect(w, status, "")

	var res openapi.CheckoutResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		b.t.Fatal(err)
	}

	return res.Data
}

func (b buyer) count(query string, args ...any) int {
	b.t.Helper()
	var n int
	if err := b.pool.QueryRow(b.t.Context(), query, args...).Scan(&n); err != nil {
		b.t.Fatal(err)
	}

	return n
}

func (b buyer) checkouts() int {
	b.t.Helper()
	return b.count(`SELECT count(*) FROM checkouts c JOIN users u ON u.id = c.user_id WHERE u.email = $1`, b.email)
}

func TestCreateCheckout(t *testing.T) {
	seller, seller2, b := newSellerClient(t), newSellerClient(t), newBuyer(t)
	seller.exec(`UPDATE stores SET name = 'A ' || name WHERE id = $1::uuid`, seller.storeID)
	seller.exec(`UPDATE stores SET name = 'B ' || name WHERE id = $1::uuid`, seller2.storeID)
	boot, mug := seller.stocked("Boot", 1000, 5), seller.stocked("Mug", 200, 5)
	lamp := seller2.stocked("Lamp", 30, 5)
	b.cart(b.set(boot, 2))
	b.cart(b.set(mug, 1))
	b.cart(b.set(lamp, 1))

	w := b.order(uuid.NewString(), `,"shipping":[{"storeId":"`+seller2.storeID+`","service":"express"}]`)
	got := b.checkout(w, 201)
	if w.Header().Get("Location") != "/v1/checkouts/"+got.Id {
		t.Errorf("location %q", w.Header().Get("Location"))
	}

	// 2.4 kg from the first store: 18000 + 2 x 8000.
	if got.Status != "pending" || got.Total.Amount != "68230" || len(got.Orders) != 2 {
		t.Fatalf("got %+v", got)
	}

	if left := time.Until(got.ExpiresAt); left < 14*time.Minute || left > 16*time.Minute {
		t.Errorf("expires in %s", left)
	}

	first, second := got.Orders[0], got.Orders[1]
	if first.Store.Id != seller.storeID || first.Subtotal.Amount != "2200" || first.ShippingFee.Amount != "34000" ||
		first.Discount.Amount != "0" || first.Total.Amount != "36200" || first.Status != "awaiting_payment" {
		t.Errorf("got %+v", first)
	}

	if second.ShippingService != "express" || second.Total.Amount != "32030" ||
		second.OrderNumber == first.OrderNumber {
		t.Errorf("got %+v", second)
	}

	if !regexp.MustCompile(`^ORD-\d{8}-\d{4,}$`).MatchString(first.OrderNumber) {
		t.Errorf("order number %s", first.OrderNumber)
	}

	for id, want := range map[string]int{boot: 2, mug: 1, lamp: 1} {
		if onHand, reserved := seller.levels(id); onHand != 5 || reserved != want {
			t.Errorf("on hand %d, reserved %d, want %d", onHand, reserved, want)
		}
	}

	if n := b.count(`SELECT count(*) FROM stock_reservations r JOIN checkouts c ON c.id = r.checkout_id
		WHERE c.id = $1::uuid AND r.status = 'active' AND r.expires_at = c.expires_at`, got.Id); n != 3 {
		t.Errorf("%d reservations", n)
	}

	if n := b.count(`SELECT count(*) FROM orders o JOIN order_status_history h ON h.order_id = o.id
		JOIN users u ON u.id = h.changed_by
		WHERE o.checkout_id = $1::uuid AND h.status = 'awaiting_payment' AND u.email = $2
		  AND o.shipping_address->>'city' = 'Bandung'`, got.Id, b.email); n != 2 {
		t.Errorf("%d orders with history and address", n)
	}

	// Later changes to the product do not change the order.
	seller.variant(seller.call("PATCH", "/variants/"+boot, `{"price":{"amount":"1","currency":"IDR"}}`), 200)
	if n := b.count(`SELECT count(*) FROM order_items i JOIN orders o ON o.id = i.order_id
		WHERE o.checkout_id = $1::uuid AND i.product_name = 'Boot' AND i.unit_price = 1000 AND i.quantity = 2`,
		got.Id); n != 1 {
		t.Errorf("%d matching items", n)
	}

	again := b.checkout(b.send("GET", "/v1/checkouts/"+got.Id, b.token, ""), 200)
	if fmt.Sprint(again) != fmt.Sprint(got) {
		t.Errorf("got %+v, want %+v", again, got)
	}

	other := newBuyer(t)
	other.expect(other.send("GET", "/v1/checkouts/"+got.Id, other.token, ""), 404, "CHECKOUT_NOT_FOUND")
	b.expect(b.send("GET", "/v1/checkouts/x", b.token, ""), 404, "CHECKOUT_NOT_FOUND")

	if cart := b.cart(b.call("GET", "", "")); cart.ItemCount != 4 {
		t.Errorf("the cart has %d items", cart.ItemCount)
	}
}

func TestCheckoutIsAllOrNothing(t *testing.T) {
	seller, b := newSellerClient(t), newBuyer(t)
	boot, mug := seller.stocked("Boot", 1000, 5), seller.publish("Mug", 200)
	seller.stock(mug.Variants[0].Id, 5, 0)
	b.cart(b.set(boot, 1))
	b.cart(b.set(mug.Variants[0].Id, 1))
	seller.product(seller.setProductStatus(mug.Id, "archived"), 200)

	key := uuid.NewString()
	b.expect(b.order(key, ""), 409, "ITEM_UNAVAILABLE")
	if _, reserved := seller.levels(boot); reserved != 0 || b.checkouts() != 0 {
		t.Errorf("%d reserved, %d checkouts", reserved, b.checkouts())
	}

	// A failed attempt can be corrected and sent with the same key.
	b.cart(b.call("DELETE", "/items/"+mug.Variants[0].Id, ""))
	b.checkout(b.order(key, ""), 201)
}

func TestCheckoutRetries(t *testing.T) {
	seller, b := newSellerClient(t), newBuyer(t)
	boot := seller.stocked("Boot", 1000, 50)
	b.cart(b.set(boot, 1))

	key := uuid.NewString()
	responses := make([]*httptest.ResponseRecorder, 10)

	var wg sync.WaitGroup
	for i := range responses { // a double tap
		wg.Go(func() { responses[i] = b.order(key, "") })
	}

	wg.Wait()

	first := b.checkout(responses[0], 201)
	for _, w := range responses {
		if got := b.checkout(w, 201); fmt.Sprint(got) != fmt.Sprint(first) ||
			w.Header().Get("Location") != "/v1/checkouts/"+first.Id {
			t.Errorf("got %+v, want %+v", got, first)
		}
	}

	if _, reserved := seller.levels(boot); reserved != 1 || b.checkouts() != 1 {
		t.Errorf("%d reserved, %d checkouts", reserved, b.checkouts())
	}

	b.expect(b.order(key, `,"voucherCode":"X"`), 422, "IDEMPOTENCY_MISMATCH")
	b.expect(b.order("x", ""), 422, "VALIDATION_ERROR")
	b.expect(b.order("", ""), 400, "BAD_REQUEST")

	// Keys belong to one user.
	other := newBuyer(t)
	other.cart(other.set(boot, 1))
	if got := other.checkout(other.order(key, ""), 201); got.Id == first.Id {
		t.Error("got the checkout of another user")
	}

	b.exec(`UPDATE idempotency_keys SET created_at = now() - interval '25 hours' WHERE key = $1`, key)
	if got := b.checkout(b.order(key, ""), 201); got.Id == first.Id || b.checkouts() != 2 {
		t.Error("the key still works after 24 hours")
	}
}

func TestUnpaidCheckoutLimit(t *testing.T) {
	seller, b := newSellerClient(t), newBuyer(t)
	boot := seller.stocked("Boot", 1000, 50)
	b.cart(b.set(boot, 1))

	responses := make([]*httptest.ResponseRecorder, 10)
	var wg sync.WaitGroup
	for i := range responses {
		wg.Go(func() { responses[i] = b.order(uuid.NewString(), "") })
	}
	wg.Wait()

	var created []openapi.Checkout
	for _, w := range responses {
		if w.Code == 201 {
			created = append(created, b.checkout(w, 201))
		} else {
			b.expect(w, 409, "CONFLICT")
		}
	}

	if _, reserved := seller.levels(boot); len(created) != 3 || reserved != 3 {
		t.Fatalf("%d checkouts, %d reserved", len(created), reserved)
	}

	// Another buyer is not held back, and an ended checkout makes room.
	other := newBuyer(t)
	other.cart(other.set(boot, 1))
	other.checkout(other.order(uuid.NewString(), ""), 201)

	b.expect(b.sendKeyed("POST", "/v1/checkouts/"+created[0].Id+"/cancel", b.token, "", ""), 204, "")
	b.checkout(b.order(uuid.NewString(), ""), 201)
	b.expect(b.order(uuid.NewString(), ""), 409, "CONFLICT")
}

func TestStockHoldingLimit(t *testing.T) {
	seller, b := newSellerClient(t), newBuyer(t)
	boot, lamp := seller.stocked("Boot", 1000, 100), seller.stocked("Lamp", 1000, 100)
	b.expect(b.set(boot, 21), 422, "VALIDATION_ERROR")

	// All unpaid checkouts count together, also when they are created at the same time.
	b.cart(b.set(boot, 8))
	responses := make([]*httptest.ResponseRecorder, 3)
	var wg sync.WaitGroup
	for i := range responses {
		wg.Go(func() { responses[i] = b.order(uuid.NewString(), "") })
	}
	wg.Wait()

	var created []openapi.Checkout
	for _, w := range responses {
		if w.Code == 201 {
			created = append(created, b.checkout(w, 201))
			continue
		}

		b.expect(w, 409, "CONFLICT")
		if !strings.Contains(w.Body.String(), "at most 20 of Boot") {
			t.Errorf("got %s", w.Body)
		}
	}

	if _, reserved := seller.levels(boot); len(created) != 2 || reserved != 16 {
		t.Fatalf("%d checkouts, %d reserved", len(created), reserved)
	}

	// Exactly the limit is fine, and so are other items and other buyers.
	b.ordered(boot, 4)
	if b.cancel(created[0].Id) != 204 {
		t.Fatal("not cancelled")
	}

	b.expect(b.call("DELETE", "/items/"+boot, ""), 200, "")
	b.ordered(lamp, 20)
	newBuyer(t).ordered(boot, 20)

	// A cart from before the limit cannot hold more either.
	old := newBuyer(t)
	old.cart(old.set(boot, 1))
	old.exec(`UPDATE cart_items i SET quantity = 21 FROM carts c JOIN users u ON u.id = c.user_id
		WHERE c.id = i.cart_id AND u.email = $1`, old.email)
	old.expect(old.order(uuid.NewString(), ""), 409, "CONFLICT")
}

func TestReservingAgainWithoutPaying(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	var canceller *checkout.Canceller
	newAPI(t, &canceller)
	boot, lamp := seller.stocked("Boot", 1000, 100), seller.stocked("Lamp", 1000, 100)

	paid := p.ordered(boot, 1)
	_, event := p.started(paid)
	if code := p.report(event); code != 200 {
		t.Fatalf("got %d", code)
	}

	// Cancelled and expired checkouts both count, and the paid one does not.
	var last openapi.Checkout
	for i := range 5 {
		last = p.ordered(boot, 1)
		if i%2 == 0 {
			if p.cancel(last.Id) != 204 {
				t.Fatal("not cancelled")
			}
			continue
		}

		p.timeOut(last.Id)
		if err := canceller.ExpireDue(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	p.cart(p.set(boot, 1))
	w := p.order(uuid.NewString(), "")
	p.expect(w, 409, "CONFLICT")
	if !strings.Contains(w.Body.String(), "Boot") || !strings.Contains(w.Body.String(), "without paying") {
		t.Errorf("got %s", w.Body)
	}

	if _, reserved := seller.levels(boot); reserved != 0 {
		t.Errorf("%d reserved", reserved)
	}

	// Other buyers and other items are not held back, and a day later it works again.
	newBuyer(t).ordered(boot, 1)
	p.expect(p.call("DELETE", "/items/"+boot, ""), 200, "")
	p.ordered(lamp, 1)
	p.expect(p.call("DELETE", "/items/"+lamp, ""), 200, "")
	p.exec(`UPDATE checkouts SET expires_at = now() - interval '25 hours' WHERE id = $1::uuid`, last.Id)
	p.ordered(boot, 1)
}

// TestManyBuyersFewItems is NFR-REL-1. It calls the service, because signing in
// 500 users takes too long.
func TestManyBuyersFewItems(t *testing.T) {
	const buyers, units = 500, 10

	seller := newSellerClient(t)
	boot, mug := seller.stocked("Boot", 1000, units), seller.stocked("Mug", 200, units)

	var (
		service *checkout.Service
		runner  *idempotency.Runner
	)

	newAPI(t, &service, &runner)

	rows, err := seller.pool.Query(t.Context(), `
		WITH u AS (
			INSERT INTO users (email, full_name, email_verified_at)
			SELECT gen_random_uuid() || '@example.com', 'Budi', now() FROM generate_series(1, $1::int) RETURNING id
		), a AS (
			INSERT INTO addresses (user_id, recipient_name, phone, line1, city, province, postal_code)
			SELECT id, 'Budi', '0812', 'Jl. Merdeka', 'Bandung', 'Jawa Barat', '40111' FROM u RETURNING id, user_id
		), c AS (
			INSERT INTO carts (user_id) SELECT id FROM u RETURNING id
		), i AS (
			INSERT INTO cart_items (cart_id, variant_id, quantity) SELECT c.id, v, 1 FROM c, unnest($2::uuid[]) v
		)
		SELECT user_id, id FROM a`, buyers, []string{boot, mug})
	if err != nil {
		t.Fatal(err)
	}

	type account struct{ UserID, AddressID uuid.UUID }
	accounts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[account])
	if err != nil || len(accounts) != buyers {
		t.Fatal(len(accounts), err)
	}

	var (
		wg      sync.WaitGroup
		created atomic.Int32
	)

	for _, a := range accounts {
		wg.Go(func() {
			req := idempotency.Request{UserID: a.UserID, Key: uuid.NewString(), Operation: "test"}
			_, err := runner.Run(t.Context(), req, func(ctx context.Context, tx pgx.Tx) (int, any, error) {
				_, err := service.Create(ctx, tx, a.UserID, checkout.Input{AddressID: a.AddressID})
				return 201, nil, err
			})

			var e *apperr.Error
			if err == nil {
				created.Add(1)
			} else if !errors.As(err, &e) || e.Code != "INSUFFICIENT_STOCK" {
				t.Error(err)
			}
		})
	}

	wg.Wait()

	if n := created.Load(); n != units {
		t.Errorf("%d checkouts for %d units", n, units)
	}

	for _, id := range []string{boot, mug} {
		if onHand, reserved := seller.levels(id); onHand != units || reserved != units {
			t.Errorf("on hand %d, reserved %d", onHand, reserved)
		}
	}
}
