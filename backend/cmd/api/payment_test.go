//go:build integration

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/modules/checkout"
	"github.com/equinox-jj/Lapak/backend/internal/paysandbox"
	"github.com/equinox-jj/Lapak/backend/internal/signature"
)

// payer is a buyer whose API uses its own payment sandbox.
type payer struct {
	buyer
	isDown *atomic.Bool // the sandbox answers with 503
}

func newPayer(t *testing.T) payer {
	t.Helper()
	p := payer{isDown: &atomic.Bool{}}

	// The sandbox and the API need each other's URL, so this one comes first.
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.engine.ServeHTTP(w, r)
	}))
	t.Cleanup(api.Close)

	var sandbox *paysandbox.Server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.isDown.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}

		sandbox.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	sandbox = paysandbox.New(paysandbox.Config{
		Secret:     paymentSecret,
		PublicURL:  server.URL,
		WebhookURL: api.URL + "/v1/webhooks/payments/sandbox",
	})
	t.Cleanup(sandbox.Close)

	t.Setenv("PAYMENT_URL", server.URL)
	p.buyer = newBuyer(t)
	return p
}

func (p payer) pay(checkoutID, key, method string) *httptest.ResponseRecorder {
	return p.sendKeyed("POST", "/v1/checkouts/"+checkoutID+"/pay", p.token, `{"method":"`+method+`"}`, key)
}

func (p payer) payment(w *httptest.ResponseRecorder) openapi.Payment {
	p.t.Helper()
	p.expect(w, 200, "")

	var res openapi.PaymentResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		p.t.Fatal(err)
	}

	return res.Data
}

// started returns a new payment for the checkout and the event that says it
// succeeded.
func (p payer) started(c openapi.Checkout) (openapi.Payment, paysandbox.Event) {
	p.t.Helper()
	started := p.payment(p.pay(c.Id, uuid.NewString(), "qris"))

	var amount int64
	if _, err := fmt.Sscan(c.Total.Amount, &amount); err != nil {
		p.t.Fatal(err)
	}

	return started, paysandbox.Event{
		ID:        uuid.NewString(),
		Reference: started.PaymentId,
		PaymentID: started.PaymentUrl[strings.LastIndex(started.PaymentUrl, "/")+1:],
		Status:    paysandbox.Succeeded,
		Amount:    amount,
	}
}

func (p payer) webhook(provider, body, sig string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/v1/webhooks/payments/"+provider, strings.NewReader(body))
	req.Header.Set(signature.Header, sig)
	w := httptest.NewRecorder()
	p.engine.ServeHTTP(w, req)
	return w
}

// report sends the event as the sandbox does.
func (p payer) report(event paysandbox.Event) int {
	body, err := json.Marshal(event)
	if err != nil {
		p.t.Error(err)
	}

	return p.webhook("sandbox", string(body), signature.Sign(paymentSecret, body, time.Now())).Code
}

func (p payer) status(paymentID string) string {
	p.t.Helper()
	var status string
	err := p.pool.QueryRow(p.t.Context(), `SELECT status FROM payments WHERE id = $1::uuid`, paymentID).Scan(&status)
	if err != nil {
		p.t.Fatal(err)
	}

	return status
}

// checkRefunded expects one refund for each order, together all of the payment.
func (p payer) checkRefunded(paymentID string, orders int) {
	p.t.Helper()
	if got := p.status(paymentID); got != "refunded" {
		p.t.Errorf("payment is %s", got)
	}

	if n := p.count(`SELECT count(*) FROM refunds WHERE payment_id = $1::uuid`, paymentID); n != orders {
		p.t.Errorf("%d refunds", n)
	}

	if n := p.count(`SELECT p.amount - sum(r.amount) FROM payments p JOIN refunds r ON r.payment_id = p.id
		WHERE p.id = $1::uuid GROUP BY p.id`, paymentID); n != 0 {
		p.t.Errorf("%d not refunded", n)
	}

	if n := p.count(`SELECT count(*) FROM outbox_events e JOIN refunds r ON r.id::text = e.payload->>'refundId'
		WHERE e.topic = 'payment.refund_requested' AND r.payment_id = $1::uuid`, paymentID); n != orders {
		p.t.Errorf("%d requests to refund", n)
	}
}

// checkPaidOnce expects a paid checkout with every effect exactly once.
func (p payer) checkPaidOnce(c openapi.Checkout) {
	p.t.Helper()
	got := p.get(c.Id)
	if got.Status != "paid" {
		p.t.Errorf("checkout is %s", got.Status)
	}

	for _, order := range got.Orders {
		if order.Status != "paid" {
			p.t.Errorf("order is %s", order.Status)
		}

		if n := p.count(`SELECT count(*) FROM order_status_history
			WHERE order_id = $1::uuid AND status = 'paid'`, order.Id); n != 1 {
			p.t.Errorf("%d entries in the history", n)
		}
	}

	for query, want := range map[string]int{
		`SELECT count(*) FROM payments WHERE status = 'succeeded' AND checkout_id = $1::text::uuid`:           1,
		`SELECT count(*) FROM stock_reservations WHERE status <> 'consumed' AND checkout_id = $1::text::uuid`: 0,
		`SELECT count(*) FROM outbox_events WHERE topic = 'checkout.paid' AND payload->>'checkoutId' = $1`:    1,
	} {
		if n := p.count(query, c.Id); n != want {
			p.t.Errorf("got %d, want %d: %s", n, want, query)
		}
	}
}

func TestPayCheckout(t *testing.T) {
	seller, seller2, p := newSellerClient(t), newSellerClient(t), newPayer(t)
	boot, lamp := seller.stocked("Boot", 1000, 5), seller2.stocked("Lamp", 30, 5)
	p.cart(p.set(boot, 2))
	c := p.ordered(lamp, 1)
	p.cart(p.set(boot, 3)) // after ordering 2

	key := uuid.NewString()
	started := p.payment(p.pay(c.Id, key, "qris"))
	if started.Status != "pending" || started.PaymentUrl == "" {
		t.Fatalf("got %+v", started)
	}

	if again := p.payment(p.pay(c.Id, key, "qris")); again != started {
		t.Errorf("got %+v, then %+v", started, again)
	}

	// The return to the shop alone proves nothing, so this waits for the webhook.
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	res, err := browser.PostForm(started.PaymentUrl, url.Values{"status": {"succeeded"}})
	if err != nil {
		t.Fatal(err)
	}

	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	if to := res.Header.Get("Location"); to != "http://web.test/checkout/"+c.Id {
		t.Errorf("returned to %q", to)
	}

	deadline := time.Now().Add(10 * time.Second)
	for ; p.get(c.Id).Status == "pending"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not paid")
		}
	}

	p.checkPaidOnce(c)
	if onHand, reserved := seller.levels(boot); onHand != 3 || reserved != 0 {
		t.Errorf("on hand %d, reserved %d", onHand, reserved)
	}

	if n := p.count(`SELECT sum(quantity) FROM stock_movements
		WHERE variant_id = $1::uuid AND reason = 'sale' AND ref_id = $2::uuid`, boot, c.Id); n != -2 {
		t.Errorf("sale of %d", n)
	}

	left := p.cart(p.call("GET", "", ""))
	if len(left.Stores) != 1 || len(left.Stores[0].Items) != 1 || left.Stores[0].Items[0].VariantId != boot ||
		left.Stores[0].Items[0].Quantity != 1 {
		t.Errorf("cart is %+v", left)
	}

	again := p.payment(p.pay(c.Id, key, "qris"))
	if again.Status != "succeeded" || again.PaymentId != started.PaymentId {
		t.Errorf("got %+v", again)
	}

	p.expect(p.pay(c.Id, uuid.NewString(), "qris"), 409, "CONFLICT")
	p.expect(p.send("POST", "/v1/checkouts/"+c.Id+"/cancel", p.token, ""), 409, "INVALID_TRANSITION")
}

func TestPayRefusals(t *testing.T) {
	seller, p, other := newSellerClient(t), newPayer(t), newBuyer(t)
	boot := seller.stocked("Boot", 1000, 9)
	c, c2, foreign := p.ordered(boot, 1), p.ordered(boot, 1), other.ordered(boot, 1)

	for _, id := range []string{"x", uuid.NewString(), foreign.Id} {
		p.expect(p.pay(id, uuid.NewString(), "qris"), 404, "CHECKOUT_NOT_FOUND")
	}

	p.expect(p.pay(c.Id, "x", "qris"), 422, "VALIDATION_ERROR")
	p.expect(p.pay(c.Id, uuid.NewString(), "cash"), 422, "VALIDATION_ERROR")

	key := uuid.NewString()
	p.payment(p.pay(c.Id, key, "qris"))
	p.expect(p.pay(c.Id, key, "ewallet"), 422, "IDEMPOTENCY_MISMATCH")
	p.expect(p.pay(c2.Id, key, "qris"), 422, "IDEMPOTENCY_MISMATCH")

	p.timeOut(c.Id) // the worker did not see it yet
	p.expect(p.pay(c.Id, uuid.NewString(), "qris"), 409, "CONFLICT")

	p.cancel(c2.Id)
	p.expect(p.pay(c2.Id, uuid.NewString(), "qris"), 409, "CONFLICT")
}

func TestPayAgainAfterProviderFailure(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	c := p.ordered(seller.stocked("Boot", 1000, 5), 1)
	key := uuid.NewString()

	p.isDown.Store(true)
	p.expect(p.pay(c.Id, key, "qris"), 502, "PAYMENT_PROVIDER_ERROR")
	p.isDown.Store(false)

	urls := make([]string, 5)

	var wg sync.WaitGroup
	for i := range urls {
		wg.Go(func() { urls[i] = p.payment(p.pay(c.Id, key, "qris")).PaymentUrl })
	}

	wg.Wait()

	for _, got := range urls {
		if got == "" || got != urls[0] {
			t.Errorf("got %q", urls)
		}
	}

	if n := p.count(`SELECT count(*) FROM payments WHERE checkout_id = $1::uuid`, c.Id); n != 1 {
		t.Errorf("%d payments", n)
	}
}

func TestWebhookCountsOnce(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	boot := seller.stocked("Boot", 1000, 5)
	c := p.ordered(boot, 2)
	started, event := p.started(c)

	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			sent := event
			if i%2 == 0 { // the same money in another event
				sent.ID = uuid.NewString()
			}

			if code := p.report(sent); code != 200 {
				t.Errorf("got %d", code)
			}
		})
	}

	wg.Wait()

	p.checkPaidOnce(c)
	if onHand, reserved := seller.levels(boot); onHand != 3 || reserved != 0 {
		t.Errorf("on hand %d, reserved %d", onHand, reserved)
	}

	if n := p.count(`SELECT count(*) FROM refunds WHERE payment_id = $1::uuid`, started.PaymentId); n != 0 {
		t.Errorf("%d refunds", n)
	}
}

func TestForgedWebhooks(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	c := p.ordered(seller.stocked("Boot", 1000, 5), 1)
	_, event := p.started(c)

	body, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}

	good := signature.Sign(paymentSecret, body, time.Now())
	old := signature.Sign(paymentSecret, body, time.Now().Add(-time.Hour))
	for name, w := range map[string]*httptest.ResponseRecorder{
		"no signature": p.webhook("sandbox", string(body), ""),
		"other secret": p.webhook("sandbox", string(body), signature.Sign("guess", body, time.Now())),
		"other body":   p.webhook("sandbox", string(body)+" ", good),
		"old":          p.webhook("sandbox", string(body), old),
	} {
		t.Log(name)
		p.expect(w, 401, "INVALID_SIGNATURE")
	}

	p.expect(p.webhook("other", string(body), good), 404, "PROVIDER_NOT_FOUND")
	for _, junk := range []string{`{`, `{}`, strings.Repeat(" ", 1<<17)} {
		sig := signature.Sign(paymentSecret, []byte(junk), time.Now())
		p.expect(p.webhook("sandbox", junk, sig), 400, "BAD_REQUEST")
	}

	if got := p.get(c.Id); got.Status != "pending" {
		t.Errorf("checkout is %s", got.Status)
	}

	if n := p.count(`SELECT count(*) FROM payment_webhook_events WHERE event_id = $1`, event.ID); n != 0 {
		t.Errorf("%d events", n)
	}
}

func TestWebhooksThatNeedAttention(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	c := p.ordered(seller.stocked("Boot", 1000, 5), 1)
	started, good := p.started(c)

	less, unknown, notOurs, status := good, good, good, good
	less.Amount--
	unknown.Reference = uuid.NewString()
	notOurs.Reference = "x"
	status.Status = "disputed"

	for problem, events := range map[string][]paysandbox.Event{
		"wrong amount":    {less},
		"unknown payment": {unknown, notOurs},
		"unknown status":  {status},
	} {
		for _, event := range events {
			event.ID = uuid.NewString()
			if code := p.report(event); code != 200 {
				t.Errorf("%s: got %d", problem, code)
			}

			if n := p.count(`SELECT count(*) FROM payment_webhook_events
				WHERE event_id = $1 AND problem = $2 AND processed_at IS NULL`, event.ID, problem); n != 1 {
				t.Errorf("%s: %d events", problem, n)
			}
		}
	}

	if got := p.get(c.Id); got.Status != "pending" || p.status(started.PaymentId) != "pending" {
		t.Errorf("got %+v", got)
	}

	if code := p.report(good); code != 200 { // the right event still works
		t.Errorf("got %d", code)
	}

	p.checkPaidOnce(c)
}

func TestLatePaymentIsRefunded(t *testing.T) {
	seller, seller2, p := newSellerClient(t), newSellerClient(t), newPayer(t)
	var canceller *checkout.Canceller
	newAPI(t, &canceller)
	boot, lamp := seller.stocked("Boot", 1000, 5), seller2.stocked("Lamp", 30, 5)
	p.cart(p.set(boot, 2))
	expired, cancelled := p.ordered(lamp, 1), p.ordered(lamp, 1)
	late, lateEvent := p.started(expired)
	late2, lateEvent2 := p.started(cancelled)

	p.timeOut(expired.Id)
	if err := canceller.ExpireDue(t.Context()); err != nil {
		t.Fatal(err)
	}

	p.cancel(cancelled.Id)

	for range 2 {
		for _, event := range []paysandbox.Event{lateEvent, lateEvent2} {
			if code := p.report(event); code != 200 {
				t.Errorf("got %d", code)
			}

			event.ID = uuid.NewString() // the same money again
			if code := p.report(event); code != 200 {
				t.Errorf("got %d", code)
			}
		}
	}

	p.checkRefunded(late.PaymentId, 2)
	p.checkRefunded(late2.PaymentId, 2)
	if a, b := p.get(expired.Id), p.get(cancelled.Id); a.Status != "expired" || b.Status != "cancelled" ||
		a.Orders[0].Status != "cancelled" {
		t.Errorf("got %+v and %+v", a, b)
	}

	if onHand, reserved := seller.levels(boot); onHand != 5 || reserved != 0 {
		t.Errorf("on hand %d, reserved %d", onHand, reserved)
	}
}

func TestSecondPaymentIsRefunded(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	boot := seller.stocked("Boot", 1000, 5)
	c := p.ordered(boot, 1)
	first, event := p.started(c)
	second, event2 := p.started(c)

	var wg sync.WaitGroup
	for _, e := range []paysandbox.Event{event, event2} {
		wg.Go(func() {
			if code := p.report(e); code != 200 {
				t.Errorf("got %d", code)
			}
		})
	}

	wg.Wait()

	p.checkPaidOnce(c)
	extra := second.PaymentId
	if p.status(extra) == "succeeded" {
		extra = first.PaymentId
	}

	p.checkRefunded(extra, 1)
	if onHand, _ := seller.levels(boot); onHand != 4 {
		t.Errorf("on hand %d", onHand)
	}
}

func TestFailedPayment(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	c := p.ordered(seller.stocked("Boot", 1000, 5), 1)
	started, event := p.started(c)

	failed := event
	failed.ID, failed.Status = uuid.NewString(), paysandbox.Failed
	if code := p.report(failed); code != 200 || p.status(started.PaymentId) != "failed" {
		t.Errorf("got %d, payment is %s", code, p.status(started.PaymentId))
	}

	if got := p.get(c.Id); got.Status != "pending" {
		t.Errorf("checkout is %s", got.Status)
	}

	second, event2 := p.started(c) // another try
	if code := p.report(event2); code != 200 {
		t.Errorf("got %d", code)
	}

	// A failure that arrives after the success changes nothing.
	failed.ID, failed.Reference = uuid.NewString(), second.PaymentId
	if code := p.report(failed); code != 200 || p.status(second.PaymentId) != "succeeded" {
		t.Errorf("got %d, payment is %s", code, p.status(second.PaymentId))
	}

	p.checkPaidOnce(c)
}

// Payments that arrive while their checkouts expire end in one of two ways: paid
// and sold, or expired and refunded.
func TestPaymentsRaceWithExpiry(t *testing.T) {
	const n, each = 20, 3 // a buyer cannot have more unpaid checkouts
	seller := newSellerClient(t)
	var canceller *checkout.Canceller
	newAPI(t, &canceller)
	boot := seller.stocked("Boot", 1000, n)

	var (
		payers    [n]payer
		checkouts [n]openapi.Checkout
		payments  [n]openapi.Payment
		events    [n]paysandbox.Event
	)

	for i := range n {
		if i%each == 0 {
			payers[i] = newPayer(t)
		} else {
			payers[i] = payers[i-1]
		}

		checkouts[i] = payers[i].ordered(boot, 1)
		payments[i], events[i] = payers[i].started(checkouts[i])
	}

	for i, c := range checkouts {
		payers[i].timeOut(c.Id)
	}

	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := canceller.ExpireDue(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}

	for i := range n { // the last to expire comes first
		wg.Go(func() {
			if code := payers[n-1-i].report(events[n-1-i]); code != 200 {
				t.Errorf("got %d", code)
			}
		})
	}

	wg.Wait()

	sold := 0
	for i, c := range checkouts {
		p := payers[i]
		if p.get(c.Id).Status == "paid" {
			sold++
			p.checkPaidOnce(c)
			continue
		}

		p.checkEnded(c.Id, "expired", "The payment time ran out.")
		p.checkRefunded(payments[i].PaymentId, 1)
	}

	t.Logf("%d of %d were paid in time", sold, n)
	if onHand, reserved := seller.levels(boot); onHand != n-sold || reserved != 0 {
		t.Errorf("on hand %d, reserved %d", onHand, reserved)
	}
}
