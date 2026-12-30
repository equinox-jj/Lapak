//go:build integration

package notification

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/mailer"
	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
)

// world is a store with an owner and an employee, and an order of a buyer.
type world struct {
	t                                         *testing.T
	pool                                      *pgxpool.Pool
	n                                         *notifier
	Buyer, Owner, Staff, Store, Order, Number string
	Checkout, Variant                         string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(pool.Close)

	cfg := config.Config{
		SMTPURL:  "smtp://localhost:1026", // the mail service in docker-compose.yml
		MailFrom: "Lapak <no-reply@lapak.local>",
		WebURL:   "http://web.test/",
	}

	m, err := mailer.New(cfg)
	if err != nil {
		t.Fatal(err)
	}

	w := &world{t: t, pool: pool, n: newNotifier(pool, NewRepository(pool), m, cfg)}
	w.Buyer, w.Owner, w.Staff = w.user(), w.user(), w.user()
	w.Number = "ORD-" + uuid.NewString()
	w.Store = w.id(`INSERT INTO stores (owner_id, name, slug, status)
		VALUES ($1::text::uuid, 'Toko ' || $1, $1, 'approved') RETURNING id`, w.Owner)
	for user, role := range map[string]string{w.Owner: "seller", w.Staff: "store_staff"} {
		w.id(`INSERT INTO user_roles (user_id, role_id, store_id)
			SELECT $1::uuid, id, $2::uuid FROM roles WHERE code = $3 RETURNING id`, user, w.Store, role)
	}

	w.Checkout = w.id(`INSERT INTO checkouts (user_id, total, expires_at)
		VALUES ($1::uuid, 1, now()) RETURNING id`, w.Buyer)
	w.Order = w.id(`INSERT INTO orders (checkout_id, store_id, order_number, shipping_address, subtotal, total)
		VALUES ($1::uuid, $2::uuid, $3, '{}', 1, 1) RETURNING id`, w.Checkout, w.Store, w.Number)
	category := w.id(`INSERT INTO categories (name, slug)
		VALUES (gen_random_uuid()::text, gen_random_uuid()::text) RETURNING id`)
	product := w.id(`INSERT INTO products (store_id, category_id, name, slug)
		VALUES ($1::uuid, $2::uuid, 'Boot', gen_random_uuid()::text) RETURNING id`, w.Store, category)
	w.Variant = w.id(`INSERT INTO product_variants (product_id, sku, price)
		VALUES ($1::uuid, 'SKU-' || $2::text, 1) RETURNING id`, product, uuid.NewString())
	return w
}

func (w *world) user() string {
	w.t.Helper()
	return w.id(`INSERT INTO users (email, full_name, email_verified_at)
		VALUES (gen_random_uuid() || '@example.com', 'Siti', now()) RETURNING id`)
}

func (w *world) id(query string, args ...any) string {
	w.t.Helper()
	var id string
	if err := w.pool.QueryRow(w.t.Context(), query, args...).Scan(&id); err != nil {
		w.t.Fatal(err)
	}

	return id
}

// event saves an event that no worker of another test picks up.
func (w *world) event(payload string, age string) outbox.Event {
	w.t.Helper()
	e := outbox.Event{Payload: []byte(payload)}
	err := w.pool.QueryRow(w.t.Context(), `
		INSERT INTO outbox_events (topic, payload, created_at, next_attempt_at)
		VALUES ('test', $1, now() - $2::interval, 'infinity') RETURNING id, created_at`, payload, age).
		Scan(&e.ID, &e.CreatedAt)
	if err != nil {
		w.t.Fatal(err)
	}

	return e
}

func (w *world) deliver(h outbox.Handler, e outbox.Event) {
	w.t.Helper()
	if err := h.Handle(w.t.Context(), e); err != nil {
		w.t.Fatal(err)
	}
}

// got lists the titles in the app and the number of emails to send.
func (w *world) got(userID string) (titles string, emails int) {
	w.t.Helper()
	err := w.pool.QueryRow(w.t.Context(), `SELECT
		(SELECT COALESCE(string_agg(title, ' | ' ORDER BY created_at), '') FROM notifications WHERE user_id = $1::uuid),
		(SELECT count(*) FROM outbox_events
			WHERE topic = 'notification.email_requested' AND payload->>'userId' = $1::uuid::text)`,
		userID).Scan(&titles, &emails)
	if err != nil {
		w.t.Fatal(err)
	}

	return titles, emails
}

func (w *world) check(who, userID, wantTitles string, wantEmails int) {
	w.t.Helper()
	if titles, emails := w.got(userID); titles != wantTitles || emails != wantEmails {
		w.t.Errorf("%s got %q and %d emails, want %q and %d", who, titles, emails, wantTitles, wantEmails)
	}
}

func (w *world) statusChanged(status, by string) string {
	if by != "" {
		by = `,"changedBy":"` + by + `"`
	}

	return `{"orderId":"` + w.Order + `","status":"` + status + `"` + by + `}`
}

func TestWhoHearsWhat(t *testing.T) {
	for name, tt := range map[string]struct {
		handler             func(*notifier) outbox.Handler
		payload             func(*world) string
		buyer, owner, staff string // NUMBER, SKU and OWNER stand for the real ones
	}{
		"paid": {
			newPaidHandler,
			func(w *world) string { return `{"checkoutId":"` + w.Checkout + `","userId":"` + w.Buyer + `"}` },
			"Your payment arrived.", "New order NUMBER.", "New order NUMBER.",
		},
		"checkout expired": {
			newExpiredHandler,
			func(w *world) string { return `{"checkoutId":"` + w.Checkout + `","userId":"` + w.Buyer + `"}` },
			"Your checkout expired because it was not paid in time.", "", "",
		},
		"assistant drafted": {
			newDraftedHandler,
			func(w *world) string { return `{"checkoutId":"` + w.Checkout + `","userId":"` + w.Buyer + `"}` },
			"Your assistant prepared a checkout. Review it to order.", "", "",
		},
		"processing": {
			newOrderHandler, func(w *world) string { return w.statusChanged("processing", w.Owner) },
			"Toko OWNER is preparing your order NUMBER.", "", "",
		},
		"shipped": {
			newOrderHandler, func(w *world) string { return w.statusChanged("shipped", w.Staff) },
			"Your order NUMBER was shipped.", "", "",
		},
		"delivered by itself": {
			newOrderHandler, func(w *world) string { return w.statusChanged("delivered", "") },
			"Your order NUMBER was delivered.", "", "",
		},
		"buyer confirmed": {
			newOrderHandler, func(w *world) string { return w.statusChanged("delivered", w.Buyer) },
			"", "", "",
		},
		"cancelled": {
			newOrderHandler, func(w *world) string { return w.statusChanged("cancelled", w.Buyer) },
			"", "Order NUMBER was cancelled. Do not ship it.", "Order NUMBER was cancelled. Do not ship it.",
		},
		"completed": {
			newOrderHandler, func(w *world) string { return w.statusChanged("completed", "") },
			"", "", "",
		},
		"low stock": {
			newLowStockHandler,
			func(w *world) string { return `{"variantId":"` + w.Variant + `","available":2}` },
			"", "Low stock: 2 left of Boot (SKU).", "Low stock: 2 left of Boot (SKU).",
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			sku := w.id(`SELECT sku FROM product_variants WHERE id = $1::uuid`, w.Variant)
			h, e := tt.handler(w.n), w.event(tt.payload(w), "0")

			w.deliver(h, e)
			w.deliver(h, e) // a retry notifies nobody again

			for _, person := range []struct{ who, id, want string }{
				{"buyer", w.Buyer, tt.buyer}, {"owner", w.Owner, tt.owner}, {"staff", w.Staff, tt.staff},
			} {
				emails := 0
				if person.want != "" {
					emails = 1
				}

				want := strings.NewReplacer("NUMBER", w.Number, "SKU", sku, "OWNER", w.Owner).Replace(person.want)
				w.check(person.who, person.id, want, emails)
			}
		})
	}
}

func TestOldEventsAreNoNews(t *testing.T) {
	w := newWorld(t)
	w.deliver(newOrderHandler(w.n), w.event(w.statusChanged("shipped", ""), "25 hours"))
	w.check("buyer", w.Buyer, "", 0)
	w.deliver(newOrderHandler(w.n), w.event(w.statusChanged("shipped", ""), "23 hours"))
	w.check("buyer", w.Buyer, "Your order "+w.Number+" was shipped.", 1)
}

func TestFailedEventCanBeRetried(t *testing.T) {
	w := newWorld(t)
	bad := w.event(`{"orderId":"`+uuid.NewString()+`","status":"shipped"}`, "0")
	if newOrderHandler(w.n).Handle(t.Context(), bad) == nil {
		t.Error("an unknown order is not an error")
	}

	if got := w.id(`SELECT (published_at IS NULL)::text FROM outbox_events WHERE id = $1`, bad.ID); got != "true" {
		t.Error("the failed event counts as done")
	}
}

func TestDisabledInApp(t *testing.T) {
	w := newWorld(t)
	w.disable(w.Buyer, OrderUpdate, InApp)
	w.deliver(newOrderHandler(w.n), w.event(w.statusChanged("shipped", ""), "0"))
	w.check("buyer", w.Buyer, "", 1)
}

func (w *world) disable(userID string, t Type, c Channel) {
	w.t.Helper()
	err := w.n.repo.SetPreference(w.t.Context(), uuid.MustParse(userID), Preference{Type: t, Channel: c})
	if err != nil {
		w.t.Fatal(err)
	}
}

func TestEmails(t *testing.T) {
	w := newWorld(t)
	send := func(userID string, kind Type) string {
		t.Helper()
		title := "Your order " + uuid.NewString() + " was shipped."
		w.deliver(newEmailHandler(w.n), w.event(
			`{"userId":"`+userID+`","type":"`+string(kind)+`","title":"`+title+`","path":"/orders/1"}`, "0"))
		return title
	}

	title := send(w.Buyer, OrderUpdate)
	text := w.inbox(w.Buyer)
	if len(text) != 1 || !strings.Contains(text[0], "Hi Siti,") || !strings.Contains(text[0], title) ||
		!strings.Contains(text[0], "http://web.test/orders/1") {
		t.Errorf("got %q", text)
	}

	unverified, suspended := w.user(), w.user()
	w.id(`UPDATE users SET email_verified_at = NULL WHERE id = $1::uuid RETURNING id`, unverified)
	w.id(`UPDATE users SET status = 'suspended' WHERE id = $1::uuid RETURNING id`, suspended)
	w.disable(w.Owner, OrderUpdate, Email)
	for _, id := range []string{unverified, suspended, w.Owner} {
		send(id, OrderUpdate)
		if got := w.inbox(id); len(got) != 0 {
			t.Errorf("got %q", got)
		}
	}

	send(w.Owner, LowStock) // the other types stay on
	if got := w.inbox(w.Owner); len(got) != 1 {
		t.Errorf("got %q", got)
	}
}

// inbox returns the texts that the mail catcher has for a user. The mail server
// has them as soon as sending returns.
func (w *world) inbox(userID string) []string {
	w.t.Helper()
	const api = "http://localhost:8026/api/v1"
	email := w.id(`SELECT email FROM users WHERE id = $1::uuid`, userID)

	var found struct{ Messages []struct{ ID string } }
	w.getJSON(api+"/search?query="+url.QueryEscape("to:"+email), &found)

	var texts []string
	for _, m := range found.Messages {
		var message struct{ Text string }
		w.getJSON(api+"/message/"+m.ID, &message)
		texts = append(texts, message.Text)
	}

	return texts
}

func (w *world) getJSON(url string, v any) {
	w.t.Helper()
	client := http.Client{Timeout: 5 * time.Second}
	res, err := client.Get(url)
	if err != nil {
		w.t.Fatal(err)
	}

	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		w.t.Fatal(err)
	}

	if err := json.Unmarshal(body, v); err != nil {
		w.t.Fatal(err)
	}
}
