//go:build integration

package main

import (
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/modules/checkout"
)

// ordered returns a new checkout of one variant.
func (b buyer) ordered(variantID string, quantity int) openapi.Checkout {
	b.t.Helper()
	b.cart(b.set(variantID, quantity))
	return b.checkout(b.order(uuid.NewString(), ""), 201)
}

func (b buyer) get(id string) openapi.Checkout {
	b.t.Helper()
	return b.checkout(b.send("GET", "/v1/checkouts/"+id, b.token, ""), 200)
}

func (b buyer) cancel(id string) int {
	return b.send("POST", "/v1/checkouts/"+id+"/cancel", b.token, "").Code
}

// timeOut makes the payment time of a checkout run out.
func (b buyer) timeOut(id string) {
	b.t.Helper()
	b.exec(`UPDATE checkouts SET expires_at = now() - interval '1 second' WHERE id = $1::uuid`, id)
}

func (b buyer) checkEnded(id, status, note string) {
	b.t.Helper()
	b.checkEndedWith(id, status, note, 1)
}

func (b buyer) checkEndedWith(id, status, note string, orders int) {
	b.t.Helper()
	got := b.get(id)
	if got.Status != openapi.CheckoutStatus(status) || got.Orders[0].Status != "cancelled" {
		b.t.Errorf("got %+v", got)
	}

	if n := b.count(`SELECT count(*) FROM order_status_history h JOIN orders o ON o.id = h.order_id
		WHERE o.checkout_id = $1::uuid AND h.status = 'cancelled' AND h.note = $2`, id, note); n != orders {
		b.t.Errorf("%d entries in the history", n)
	}

	if n := b.count(`SELECT count(*) FROM stock_reservations
		WHERE checkout_id = $1::uuid AND status <> 'released'`, id); n != 0 {
		b.t.Errorf("%d reservations are not released", n)
	}
}

func TestCancelCheckout(t *testing.T) {
	seller, b, other := newSellerClient(t), newBuyer(t), newBuyer(t)
	boot := seller.stocked("Boot", 1000, 5)
	id := b.ordered(boot, 5).Id

	other.expect(other.send("POST", "/v1/checkouts/"+id+"/cancel", other.token, ""), 404, "CHECKOUT_NOT_FOUND")
	b.expect(b.send("POST", "/v1/checkouts/x/cancel", b.token, ""), 404, "CHECKOUT_NOT_FOUND")

	var wg sync.WaitGroup
	for range 10 { // stock must come back only once
		wg.Go(func() {
			if code := b.cancel(id); code != 204 {
				t.Errorf("got %d", code)
			}
		})
	}

	wg.Wait()

	b.checkEnded(id, "cancelled", "The buyer cancelled before paying.")
	if onHand, reserved := seller.levels(boot); onHand != 5 || reserved != 0 {
		t.Errorf("on hand %d, reserved %d", onHand, reserved)
	}

	paid := b.ordered(boot, 5).Id // the stock can be ordered again
	b.exec(`UPDATE checkouts SET status = 'paid' WHERE id = $1::uuid`, paid)
	b.expect(b.send("POST", "/v1/checkouts/"+paid+"/cancel", b.token, ""), 409, "INVALID_TRANSITION")
	if _, reserved := seller.levels(boot); reserved != 5 {
		t.Errorf("reserved %d", reserved)
	}
}

func TestExpireCheckouts(t *testing.T) {
	seller, b := newSellerClient(t), newBuyer(t)
	boot := seller.stocked("Boot", 1000, 10)
	var canceller *checkout.Canceller
	newAPI(t, &canceller)

	late, late2, current := b.ordered(boot, 1).Id, b.ordered(boot, 2).Id, b.ordered(boot, 4).Id
	b.timeOut(late)
	b.timeOut(late2)

	errs := make([]error, 4)

	var wg sync.WaitGroup
	for i := range errs { // several workers at once
		wg.Go(func() { errs[i] = canceller.ExpireDue(t.Context()) })
	}

	wg.Wait()

	for _, err := range errs {
		if err != nil {
			t.Error(err)
		}
	}

	b.checkEnded(late, "expired", "The payment time ran out.")
	b.checkEnded(late2, "expired", "The payment time ran out.")
	if got := b.get(current); got.Status != "pending" || got.Orders[0].Status != "awaiting_payment" {
		t.Errorf("got %+v", got)
	}

	if onHand, reserved := seller.levels(boot); onHand != 10 || reserved != 4 {
		t.Errorf("on hand %d, reserved %d", onHand, reserved)
	}

	if n := b.count(`SELECT count(*) FROM outbox_events WHERE topic = 'checkout.expired'
		AND payload->>'checkoutId' IN ($1, $2, $3)`, late, late2, current); n != 2 {
		t.Errorf("%d events", n)
	}

	b.expect(b.send("POST", "/v1/checkouts/"+late+"/cancel", b.token, ""), 409, "INVALID_TRANSITION")
}

func TestOneBrokenCheckoutDoesNotStopExpiry(t *testing.T) {
	seller, b := newSellerClient(t), newBuyer(t)
	boot, mug := seller.stocked("Boot", 1000, 5), seller.stocked("Mug", 1000, 5)
	var canceller *checkout.Canceller
	newAPI(t, &canceller)

	broken := b.ordered(boot, 1).Id
	b.cart(b.call("DELETE", "/items/"+boot, ""))
	fine := b.ordered(mug, 1).Id
	b.timeOut(broken)
	b.timeOut(fine)

	// The broken one comes first, and has nothing to release.
	b.exec(`UPDATE checkouts SET expires_at = now() - interval '1 hour' WHERE id = $1::uuid`, broken)
	seller.stock(boot, 5, 0)

	if canceller.ExpireDue(t.Context()) == nil {
		t.Error("the failure is not reported")
	}

	b.checkEnded(fine, "expired", "The payment time ran out.")
	if got := b.get(broken); got.Status != "pending" {
		t.Errorf("got %+v", got)
	}

	seller.stock(boot, 5, 1) // repaired
	if err := canceller.ExpireDue(t.Context()); err != nil {
		t.Error(err)
	}

	b.checkEnded(broken, "expired", "The payment time ran out.")
}
