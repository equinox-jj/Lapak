//go:build integration

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
)

// Midtrans refunds QRIS. A bank transfer stays pending for someone to send back.
func TestRefundsWithMidtrans(t *testing.T) {
	var calls sync.Map
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Store(r.URL.Path, true)
		_, _ = io.WriteString(w, `{"status_code":"200"}`)
	}))
	t.Cleanup(provider.Close)
	t.Setenv("MIDTRANS_SERVER_KEY", "server-key")
	t.Setenv("MIDTRANS_SIGNATURE_KEY", "signature-key")
	t.Setenv("MIDTRANS_API_URL", provider.URL)

	var pool *pgxpool.Pool
	app := fxtest.New(t, options(), fx.Populate(&pool))
	app.RequireStart()
	t.Cleanup(func() { app.RequireStop() })

	for method, want := range map[string]string{"qris": "succeeded", "bank_transfer": "pending"} {
		ref := uuid.NewString()
		var id string
		err := pool.QueryRow(t.Context(), `
			WITH u AS (
				INSERT INTO users (email, full_name) VALUES (gen_random_uuid() || '@example.com', 'Budi') RETURNING id
			), s AS (
				INSERT INTO stores (owner_id, name, slug)
				SELECT id, gen_random_uuid()::text, gen_random_uuid()::text FROM u RETURNING id
			), c AS (
				INSERT INTO checkouts (user_id, status, total, expires_at)
				SELECT id, 'expired', 700, now() FROM u RETURNING id
			), o AS (
				INSERT INTO orders (checkout_id, store_id, order_number, status, shipping_address, subtotal, total)
				SELECT c.id, s.id, gen_random_uuid()::text, 'cancelled', '{}', 700, 700 FROM c, s RETURNING id
			), p AS (
				INSERT INTO payments (checkout_id, provider, provider_ref, method, amount, status)
				SELECT id, 'midtrans', $1::text, $2::text, 700, 'refunded' FROM c RETURNING id
			), r AS (
				INSERT INTO refunds (payment_id, order_id, amount) SELECT p.id, o.id, 700 FROM p, o RETURNING id
			)
			SELECT id FROM r`, ref, method).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}

		_, err = pool.Exec(t.Context(), `INSERT INTO outbox_events (topic, payload)
			VALUES ('payment.refund_requested', jsonb_build_object('refundId', $1::text))`, id)
		if err != nil {
			t.Fatal(err)
		}

		var (
			status string
			isDone bool
		)

		for deadline := time.Now().Add(10 * time.Second); !isDone; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: not handled", method)
			}

			err := pool.QueryRow(t.Context(), `SELECT r.status, e.published_at IS NOT NULL
				FROM refunds r JOIN outbox_events e ON e.payload->>'refundId' = r.id::text
				WHERE r.id = $1::uuid`, id).Scan(&status, &isDone)
			if err != nil {
				t.Fatal(err)
			}
		}

		_, isCalled := calls.Load("/v2/" + ref + "/refund")
		if status != want || isCalled != (method == "qris") {
			t.Errorf("%s: refund is %s, sent %v", method, status, isCalled)
		}
	}
}
