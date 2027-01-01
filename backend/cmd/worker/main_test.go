//go:build integration

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/equinox-jj/Lapak/backend/internal/paysandbox"
)

const mailAPI = "http://localhost:8026/api/v1" // the mail service in docker-compose.yml

const paymentSecret = "payment-secret-for-the-integration-tests"

func TestMain(m *testing.M) {
	_ = os.Setenv("PAYMENT_SECRET", paymentSecret)
	_ = os.Setenv("PAYMENT_URL", "http://127.0.0.1:1") // nothing answers
	_ = os.Unsetenv("MIDTRANS_SERVER_KEY")
	_ = os.Unsetenv("FIREBASE_SERVICE_ACCOUNT")
	os.Exit(m.Run())
}

func TestSendsAccountEmails(t *testing.T) {
	var pool *pgxpool.Pool
	app := fxtest.New(t, options(), fx.Populate(&pool))
	app.RequireStart()
	t.Cleanup(func() { app.RequireStop() })

	for _, tt := range []struct {
		topic, path, purpose string
		minutes              float64
	}{
		{"user.registered", "verify", "verify_email", 24 * 60},
		{"user.password_reset_requested", "reset", "reset_password", 30},
	} {
		t.Run(tt.topic, func(t *testing.T) {
			email := uuid.NewString() + "@example.com"
			_, err := pool.Exec(t.Context(), `
				WITH u AS (INSERT INTO users (email, full_name) VALUES ($1, 'Siti Nurhalizá') RETURNING id)
				INSERT INTO outbox_events (topic, payload)
				SELECT $2, jsonb_build_object('userId', id) FROM u`, email, tt.topic)
			if err != nil {
				t.Fatal(err)
			}

			text := waitForEmail(t, email)
			if !strings.HasPrefix(text, "Hi Siti Nurhalizá,") {
				t.Errorf("email text: %s", text)
			}

			link := regexp.MustCompile(`http://\S+/` + tt.path + `\?token=([\w-]{43})\s`).FindStringSubmatch(text)
			if link == nil {
				t.Fatalf("no link in: %s", text)
			}

			var minutes float64
			err = pool.QueryRow(t.Context(), `
				SELECT round(extract(epoch FROM expires_at - now()) / 60)
				FROM verification_tokens t JOIN users u ON u.id = t.user_id
				WHERE u.email = $1 AND purpose = $2 AND token_hash = encode(sha256($3::text::bytea), 'hex')`,
				email, tt.purpose, link[1]).Scan(&minutes)
			if err != nil || minutes != tt.minutes {
				t.Errorf("token lasts %v minutes, %v", minutes, err)
			}
		})
	}
}

func waitForEmail(t *testing.T, to string) string {
	t.Helper()
	var found struct{ Messages []struct{ ID string } }
	for deadline := time.Now().Add(10 * time.Second); len(found.Messages) == 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no email arrived")
		}

		getJSON(t, mailAPI+"/search?query="+url.QueryEscape("to:"+to), &found)
	}

	var message struct{ Text string }
	getJSON(t, mailAPI+"/message/"+found.Messages[0].ID, &message)
	return strings.ReplaceAll(message.Text, "\r\n", "\n")
}

func getJSON(t *testing.T, url string, v any) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}

	defer res.Body.Close()

	if err := json.NewDecoder(res.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func TestRunsJobs(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}

	defer pool.Close()

	var checkoutID, userID string
	err = pool.QueryRow(t.Context(), `
		WITH u AS (
			INSERT INTO users (email, full_name) VALUES (gen_random_uuid() || '@example.com', 'Budi') RETURNING id
		), k AS (
			INSERT INTO idempotency_keys (user_id, key, request_hash, created_at)
			SELECT id, unnest(ARRAY['old', 'new']), '', unnest(ARRAY[now() - interval '25 hours', now()]) FROM u
		)
		INSERT INTO checkouts (user_id, total, expires_at) SELECT id, 0, now() FROM u RETURNING id, user_id`).
		Scan(&checkoutID, &userID)
	if err != nil {
		t.Fatal(err)
	}

	app := fxtest.New(t, options())
	app.RequireStart()
	t.Cleanup(func() { app.RequireStop() })

	var status, keys string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		err := pool.QueryRow(t.Context(), `SELECT status,
			(SELECT string_agg(key, ' ') FROM idempotency_keys WHERE user_id = $2::uuid)
			FROM checkouts WHERE id = $1::uuid`, checkoutID, userID).Scan(&status, &keys)
		if err != nil {
			t.Fatal(err)
		}

		if status == "expired" && keys == "new" {
			return
		}
	}

	t.Errorf("checkout is %s, keys are %q", status, keys)
}

func TestSendsRefunds(t *testing.T) {
	var refunds sync.Map // amount by refund ID, as the provider got it
	sandbox := paysandbox.New(paysandbox.Config{Secret: paymentSecret})
	t.Cleanup(sandbox.Close)

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}

		var refund paysandbox.RefundRequest
		if err := json.Unmarshal(body, &refund); err != nil || r.URL.Path != "/refunds" {
			t.Errorf("got %s %s", r.URL, body)
		}

		refunds.Store(refund.ID, refund)
		r.Body = io.NopCloser(bytes.NewReader(body))
		sandbox.ServeHTTP(w, r) // checks the signature
	}))
	t.Cleanup(provider.Close)
	t.Setenv("PAYMENT_URL", provider.URL)

	var pool *pgxpool.Pool
	app := fxtest.New(t, options(), fx.Populate(&pool))
	app.RequireStart()
	t.Cleanup(func() { app.RequireStop() })

	var id string
	err := pool.QueryRow(t.Context(), `
		WITH u AS (
			INSERT INTO users (email, full_name) VALUES (gen_random_uuid() || '@example.com', 'Budi') RETURNING id
		), s AS (
			INSERT INTO stores (owner_id, name, slug) SELECT id, 'Toko', gen_random_uuid()::text FROM u RETURNING id
		), c AS (
			INSERT INTO checkouts (user_id, status, total, expires_at)
			SELECT id, 'expired', 700, now() FROM u RETURNING id
		), o AS (
			INSERT INTO orders (checkout_id, store_id, order_number, status, shipping_address, subtotal, total)
			SELECT c.id, s.id, gen_random_uuid()::text, 'cancelled', '{}', 700, 700 FROM c, s RETURNING id
		), p AS (
			INSERT INTO payments (checkout_id, provider, provider_ref, amount, status)
			SELECT id, 'sandbox', 'pay_' || id, 700, 'refunded' FROM c RETURNING id
		)
		INSERT INTO refunds (payment_id, order_id, amount) SELECT p.id, o.id, 700 FROM p, o RETURNING id`).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}

	_, err = pool.Exec(t.Context(), `INSERT INTO outbox_events (topic, payload)
		VALUES ('payment.refund_requested', jsonb_build_object('refundId', $1::text))`, id)
	if err != nil {
		t.Fatal(err)
	}

	var status string
	for deadline := time.Now().Add(10 * time.Second); status != "succeeded"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("refund is %s", status)
		}

		err := pool.QueryRow(t.Context(), `SELECT status FROM refunds WHERE id = $1::uuid`, id).Scan(&status)
		if err != nil {
			t.Fatal(err)
		}
	}

	got, _ := refunds.Load(id)
	refund, _ := got.(paysandbox.RefundRequest)
	if refund.Amount != 700 || !strings.HasPrefix(refund.PaymentID, "pay_") {
		t.Errorf("the provider got %+v", got)
	}
}

// An event becomes a notification and an email.
func TestNotifies(t *testing.T) {
	var pool *pgxpool.Pool
	app := fxtest.New(t, options(), fx.Populate(&pool))
	app.RequireStart()
	t.Cleanup(func() { app.RequireStop() })

	email := uuid.NewString() + "@example.com"
	_, err := pool.Exec(t.Context(), `
		WITH u AS (
			INSERT INTO users (email, full_name, email_verified_at) VALUES ($1, 'Budi', now()) RETURNING id
		)
		INSERT INTO outbox_events (topic, payload)
		SELECT 'checkout.expired', jsonb_build_object('checkoutId', gen_random_uuid(), 'userId', id) FROM u`, email)
	if err != nil {
		t.Fatal(err)
	}

	if text := waitForEmail(t, email); !strings.Contains(text, "Your checkout expired") {
		t.Errorf("email text: %s", text)
	}

	var n int
	err = pool.QueryRow(t.Context(), `SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id
		WHERE u.email = $1 AND n.type = 'order_update'`, email).Scan(&n)
	if err != nil || n != 1 {
		t.Errorf("%d notifications, %v", n, err)
	}
}
