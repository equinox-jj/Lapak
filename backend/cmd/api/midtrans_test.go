//go:build integration

package main

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

// Midtrans reports a status several times on the way to the money, and only the
// settlement counts.
func TestPayWithMidtrans(t *testing.T) {
	snap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		token := uuid.NewString()
		_, _ = io.WriteString(w, `{"token":"`+token+`","redirect_url":"https://pay.test/`+token+`"}`)
	}))
	t.Cleanup(snap.Close)
	t.Setenv("MIDTRANS_SERVER_KEY", "server-key")
	t.Setenv("MIDTRANS_SIGNATURE_KEY", "signature-key")
	t.Setenv("MIDTRANS_SNAP_URL", snap.URL)
	t.Setenv("MIDTRANS_API_URL", snap.URL)

	seller, p := newSellerClient(t), payer{buyer: newBuyer(t)}
	c := p.ordered(seller.stocked("Boot", 1000, 5), 1)
	started := p.payment(p.pay(c.Id, uuid.NewString(), "qris"))

	transaction := uuid.NewString()
	report := func(code, status, key string) *httptest.ResponseRecorder {
		amount := c.Total.Amount + ".00"
		sum := sha512.Sum512([]byte(started.PaymentId + code + amount + key))
		body, err := json.Marshal(map[string]string{
			"transaction_id": transaction, "transaction_status": status, "order_id": started.PaymentId,
			"status_code": code, "gross_amount": amount, "signature_key": hex.EncodeToString(sum[:]),
		})
		if err != nil {
			t.Fatal(err)
		}

		return p.webhook("midtrans", string(body), "")
	}

	p.expect(report("200", "settlement", "guess"), 401, "INVALID_SIGNATURE")
	p.expect(p.webhook("sandbox", `{}`, ""), 404, "PROVIDER_NOT_FOUND")
	p.expect(report("201", "pending", "signature-key"), 200, "")
	if got := p.get(c.Id); got.Status != "pending" {
		t.Errorf("checkout is %s", got.Status)
	}

	for range 2 {
		p.expect(report("200", "settlement", "signature-key"), 200, "")
	}

	p.checkPaidOnce(c)
	if n := p.count(`SELECT count(*) FROM payments WHERE id = $1::uuid AND provider = 'midtrans'
		AND provider_ref = '`+transaction+`'`, started.PaymentId); n != 1 {
		t.Error("the payment does not have the transaction ID, which refunds need")
	}

	if n := p.count(`SELECT count(*) FROM payment_webhook_events
		WHERE event_id LIKE $1 || ':%' AND problem IS NULL AND processed_at IS NOT NULL`, transaction); n != 2 {
		t.Errorf("%d events", n)
	}
}
