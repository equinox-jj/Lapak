//go:build integration

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

func (s shopper) notifications(query string) openapi.NotificationPageResponse {
	s.t.Helper()
	w := s.send("GET", "/v1/notifications"+query, s.token, "")
	s.expect(w, 200, "")

	var res openapi.NotificationPageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		s.t.Fatal(err)
	}

	return res
}

func TestNotifications(t *testing.T) {
	s, other := newShopper(t), newShopper(t)
	if page := s.notifications(""); page.Data == nil || len(page.Data) != 0 {
		t.Errorf("got %+v", page)
	}

	orderID := uuid.NewString()
	s.exec(`INSERT INTO notifications (user_id, type, title, data, created_at)
		SELECT id, 'order_update', 'News ' || n, jsonb_build_object('orderId', $2::text), now() - n * interval '1 hour'
		FROM users, generate_series(1, 3) n WHERE email = $1`, s.email, orderID)

	page := s.notifications("?limit=2")
	if len(page.Data) != 2 || !page.Pagination.HasMore || page.Data[0].Title != "News 1" || page.Data[0].IsRead ||
		page.Data[0].Data.OrderId == nil || *page.Data[0].Data.OrderId != orderID {
		t.Fatalf("got %+v", page)
	}

	last := s.notifications("?limit=2&cursor=" + *page.Pagination.NextCursor)
	if len(last.Data) != 1 || last.Data[0].Title != "News 3" || last.Pagination.HasMore {
		t.Errorf("got %+v", last)
	}

	read := "/v1/notifications/" + page.Data[0].Id + "/read"
	other.expect(other.send("POST", read, other.token, ""), 404, "NOTIFICATION_NOT_FOUND")
	s.expect(s.send("POST", "/v1/notifications/x/read", s.token, ""), 404, "NOTIFICATION_NOT_FOUND")
	for range 2 {
		if w := s.send("POST", read, s.token, ""); w.Code != 204 {
			t.Errorf("got %d %s", w.Code, w.Body)
		}
	}

	if page := s.notifications("?unread=true"); len(page.Data) != 2 || page.Data[0].Title != "News 2" {
		t.Errorf("got %+v", page)
	}

	if page := s.notifications(""); len(page.Data) != 3 || !page.Data[0].IsRead {
		t.Errorf("got %+v", page)
	}

	if page := other.notifications(""); len(page.Data) != 0 {
		t.Errorf("got %+v", page)
	}

	s.expect(s.send("GET", "/v1/notifications?cursor=x", s.token, ""), 422, "VALIDATION_ERROR")
	s.expect(s.send("GET", "/v1/notifications", "", ""), 401, "UNAUTHORIZED")
}

func TestNotificationPreferences(t *testing.T) {
	const path = "/v1/me/notification-preferences"
	s := newShopper(t)
	off := func() string {
		w := s.send("GET", path, s.token, "")
		s.expect(w, 200, "")

		var res openapi.NotificationPreferencesResponse
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || len(res.Data) != 12 {
			t.Fatalf("got %s, %v", w.Body, err)
		}

		var list []string
		for _, p := range res.Data {
			if !p.Enabled {
				list = append(list, string(p.Type)+" "+string(p.Channel))
			}
		}

		return strings.Join(list, ", ")
	}
	set := func(kind, channel, enabled string) *httptest.ResponseRecorder {
		return s.send("PUT", path, s.token,
			`{"type":"`+kind+`","channel":"`+channel+`","enabled":`+enabled+`}`)
	}

	if got := off(); got != "" {
		t.Errorf("off at first: %s", got)
	}

	if a, b := set("low_stock", "email", "false").Code, set("order_update", "in_app", "false").Code; a != 204 ||
		b != 204 {
		t.Errorf("got %d %d", a, b)
	}

	if got := off(); got != "order_update in_app, low_stock email" {
		t.Errorf("off: %s", got)
	}

	set("low_stock", "email", "true")
	if got := off(); got != "order_update in_app" {
		t.Errorf("off: %s", got)
	}

	set("low_stock", "push", "false")
	if got := off(); got != "order_update in_app, low_stock push" {
		t.Errorf("off: %s", got)
	}

	s.expect(set("security", "email", "false"), 422, "VALIDATION_ERROR")
	s.expect(set("low_stock", "fax", "false"), 422, "VALIDATION_ERROR")
}

func TestDeviceToken(t *testing.T) {
	const path = "/v1/me/device-tokens"
	s, other := newShopper(t), newShopper(t)
	set := func(s shopper, token, platform string) *httptest.ResponseRecorder {
		return s.send("PUT", path, s.token, `{"token":"`+token+`","platform":"`+platform+`"}`)
	}

	// phones lists the tokens that a user has, in the order they signed in.
	phones := func(s shopper) string {
		t.Helper()
		var list string
		err := s.pool.QueryRow(t.Context(), `SELECT COALESCE(string_agg(d.token, ' ' ORDER BY x.created_at), '')
			FROM device_tokens d JOIN sessions x ON x.id = d.session_id JOIN users u ON u.id = x.user_id
			WHERE u.email = $1`, s.email).Scan(&list)
		if err != nil {
			t.Fatal(err)
		}

		return list
	}

	first, second := uuid.NewString(), uuid.NewString()
	for _, token := range []string{first, first, second} { // Firebase replaces tokens
		s.expect(set(s, token, "android"), 204, "")
	}

	if got := phones(s); got != second {
		t.Errorf("got %q", got)
	}

	tablet := s
	tablet.token = s.tokens(s.login(s.email, password)).AccessToken
	s.expect(set(tablet, first, "ios"), 204, "")
	if got := phones(s); got != second+" "+first {
		t.Errorf("got %q", got)
	}

	// Another user signs in on the same phone.
	s.expect(set(other, second, "android"), 204, "")
	if mine, theirs := phones(s), phones(other); mine != first || theirs != second {
		t.Errorf("got %q and %q", mine, theirs)
	}

	s.expect(set(s, "", "android"), 422, "VALIDATION_ERROR")
	s.expect(set(s, strings.Repeat("x", 4097), "android"), 422, "VALIDATION_ERROR")
	s.expect(set(s, first, "web"), 422, "VALIDATION_ERROR")
	s.expect(s.send("PUT", path, "", "{}"), 401, "UNAUTHORIZED")
	s.expect(s.send("PUT", path, s.agentToken(everyScope).Secret, "{}"), 403, "AGENT_FORBIDDEN")
}

// streamed is one server-sent event.
type streamed struct {
	ID   string
	Data openapi.OrderEvent
}

// follow connects to the stream of an order and returns its events. The channel
// closes when the stream ends.
func (b buyer) follow(baseURL, orderID, lastEventID string) <-chan streamed {
	b.t.Helper()
	req, err := http.NewRequestWithContext(b.t.Context(), "GET", baseURL+"/v1/orders/"+orderID+"/events", nil)
	if err != nil {
		b.t.Fatal(err)
	}

	req.Header.Set("Authorization", "Bearer "+b.token)
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}

	res, err := http.DefaultClient.Do(req) //nolint:bodyclose // closed below
	if err != nil {
		b.t.Fatal(err)
	}

	if got := res.Header.Get("Content-Type"); res.StatusCode != 200 || got != "text/event-stream" {
		b.t.Fatalf("got %d %s", res.StatusCode, got)
	}

	events := make(chan streamed, 20)
	go func() {
		defer close(events)
		defer res.Body.Close()

		var e streamed
		for lines := bufio.NewScanner(res.Body); lines.Scan(); {
			name, value, _ := strings.Cut(lines.Text(), ": ")
			switch name {
			case "id":
				e.ID = value
			case "data":
				if err := json.Unmarshal([]byte(value), &e.Data); err != nil {
					b.t.Error(err)
				}

				events <- e
			}
		}
	}()

	return events
}

func next(t *testing.T, events <-chan streamed, status string) streamed {
	t.Helper()
	select {
	case e, ok := <-events:
		if !ok || string(e.Data.Status) != status || e.ID == "" {
			t.Fatalf("got %+v, want %s", e, status)
		}

		return e
	case <-time.After(5 * time.Second): // US-ORD-3
		t.Fatalf("%s did not arrive in 5 seconds", status)
		return streamed{}
	}
}

func TestOrderStream(t *testing.T) {
	seller, p, other := newSellerClient(t), newPayer(t), newBuyer(t)
	server := httptest.NewServer(p.engine)
	t.Cleanup(server.Close)

	id := p.paid(seller.stocked("Boot", 1000, 5), 1).Orders[0].Id
	events := p.follow(server.URL, id, "")
	next(t, events, "awaiting_payment")
	paid := next(t, events, "paid")

	seller.readOrder(seller.call("POST", "/orders/"+id+"/accept", ""))
	next(t, events, "processing")
	seller.readOrder(seller.call("POST", "/orders/"+id+"/ship", shipment))
	if e := next(t, events, "shipped"); e.Data.By != "store" {
		t.Errorf("got %+v", e)
	}

	// Connecting again gives what was missed.
	again := p.follow(server.URL, id, paid.ID)
	next(t, again, "processing")
	next(t, again, "shipped")

	other.expect(other.onOrder("GET", "/"+id+"/events"), 404, "ORDER_NOT_FOUND")
	p.expect(p.onOrder("GET", "/x/events"), 404, "ORDER_NOT_FOUND")
}

func TestStreamLimit(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	server := httptest.NewServer(p.engine)
	t.Cleanup(server.Close)
	id := p.paid(seller.stocked("Boot", 1000, 5), 1).Orders[0].Id

	get := func(ctx context.Context) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/v1/orders/"+id+"/events", nil)
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set("Authorization", "Bearer "+p.token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { _ = res.Body.Close() })
		return res
	}

	first, leave := context.WithCancel(t.Context())
	defer leave()

	get(first) //nolint:bodyclose // get closes it
	for range 4 {
		if res := get(t.Context()); res.StatusCode != 200 { //nolint:bodyclose // get closes it
			t.Fatalf("got %d", res.StatusCode)
		}
	}

	res := get(t.Context()) //nolint:bodyclose // get closes it
	if res.StatusCode != 429 || res.Header.Get("Retry-After") == "" {
		t.Fatalf("got %d, Retry-After %q", res.StatusCode, res.Header.Get("Retry-After"))
	}

	leave() // which the server notices a moment later
	end := time.Now().Add(5 * time.Second)
	for get(t.Context()).StatusCode != 200 { //nolint:bodyclose // get closes it
		if time.Now().After(end) {
			t.Fatal("a closed stream still counts")
		}

		time.Sleep(50 * time.Millisecond)
	}
}

// Open streams must not keep the API from stopping.
func TestStopWithAnOpenStream(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	id := p.paid(seller.stocked("Boot", 1000, 5), 1).Orders[0].Id

	ln, err := net.Listen("tcp", "127.0.0.1:0") // finds a free port
	if err != nil {
		t.Fatal(err)
	}

	addr := ln.Addr().String()
	_ = ln.Close()
	t.Setenv("HTTP_ADDR", addr)

	var engine *gin.Engine
	app := fxtest.New(t, options(), fx.Populate(&engine))
	app.RequireStart()
	events := p.follow("http://"+addr, id, "")
	next(t, events, "awaiting_payment")
	next(t, events, "paid")

	start := time.Now()
	app.RequireStop()
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("stopping took %s", took)
	}

	if _, ok := <-events; ok {
		t.Error("the stream goes on")
	}
}
