package paysandbox

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/equinox-jj/Lapak/backend/internal/signature"
)

const request = `{"reference":"ref-1","amount":46030,"method":"qris","returnUrl":"http://web.test/checkout/1"}`

// post sends a body as the API does.
func post(t *testing.T, s *Server, path, body, secret string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set(signature.Header, signature.Sign(secret, []byte(body), time.Now()))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

func create(t *testing.T, s *Server, body string) PaymentResponse {
	t.Helper()
	w := post(t, s, "/payments", body, "secret")
	var res PaymentResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); w.Code != 200 || err != nil {
		t.Fatalf("got %d %s, %v", w.Code, w.Body, err)
	}

	return res
}

func TestCreateAndRefund(t *testing.T) {
	s := New(Config{Secret: "secret", PublicURL: "http://pay.test/"})
	defer s.Close()

	first, again := create(t, s, request), create(t, s, request)
	if first != again || first.URL != "http://pay.test/pay/"+first.ID {
		t.Errorf("got %+v, then %+v", first, again)
	}

	if other := create(t, s, strings.Replace(request, "ref-1", "ref-2", 1)); other.ID == first.ID {
		t.Error("two references share a payment")
	}

	refund := `{"id":"refund-1","paymentId":"` + first.ID + `","amount":1}`
	for name, tt := range map[string]struct {
		path, body, secret string
		want               int
	}{
		"refund":             {"/refunds", refund, "secret", 200},
		"forged refund":      {"/refunds", refund, "guess", 401},
		"forged payment":     {"/payments", request, "guess", 401},
		"no amount":          {"/payments", `{"reference":"ref-3"}`, "secret", 422},
		"not JSON":           {"/payments", `{`, "secret", 400},
		"body that is large": {"/payments", strings.Repeat(" ", maxBody+1), "secret", 400},
	} {
		if got := post(t, s, tt.path, tt.body, tt.secret).Code; got != tt.want {
			t.Errorf("%s: got %d", name, got)
		}
	}
}

func TestCustomerPays(t *testing.T) {
	events := make(chan Event, 10)
	calls := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !signature.Valid("secret", r.Header.Get(signature.Header), body, time.Now()) {
			t.Error("the webhook has a bad signature")
		}

		if calls++; calls == 1 { // the sandbox must try again
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		var event Event
		if err := json.Unmarshal(body, &event); err != nil {
			t.Error(err)
		}

		events <- event
	}))
	defer api.Close()

	s := New(Config{Secret: "secret", WebhookURL: api.URL})
	defer s.Close()

	p := create(t, s, request)
	click := func(path, status string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(url.Values{"status": {status}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}
	show := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}

	if w := show(p.URL); w.Code != 200 || !strings.Contains(w.Body.String(), "Rp46030") {
		t.Errorf("got %d %s", w.Code, w.Body)
	}

	if a, b, c := show("/pay/x").Code, click("/pay/x", Succeeded).Code, click(p.URL, "free").Code; a != 404 ||
		b != 404 || c != 422 {
		t.Errorf("got %d %d %d", a, b, c)
	}

	for _, status := range []string{Succeeded, Failed} { // the second click changes nothing
		if w := click(p.URL, status); w.Code != 303 || w.Header().Get("Location") != "http://web.test/checkout/1" {
			t.Errorf("got %d %s", w.Code, w.Header())
		}
	}

	select {
	case got := <-events:
		want := Event{ID: got.ID, Reference: "ref-1", PaymentID: p.ID, Status: Succeeded, Amount: 46030}
		if got != want || got.ID == "" {
			t.Errorf("got %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no webhook arrived")
	}

	if w := show(p.URL); !strings.Contains(w.Body.String(), "has succeeded") {
		t.Errorf("got %s", w.Body)
	}

	if len(events) != 0 {
		t.Error("a second webhook arrived")
	}
}
