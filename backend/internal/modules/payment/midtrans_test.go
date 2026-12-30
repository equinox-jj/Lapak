package payment

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
)

// newTestMidtrans returns a provider whose requests go to answer, which gets the
// method and path, and the body.
func newTestMidtrans(t *testing.T, answer func(call, body string) (int, string)) Provider {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, _ := r.BasicAuth(); user != "server-key" || password != "" {
			t.Errorf("signed in as %q %q", user, password)
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}

		status, res := answer(r.Method+" "+r.URL.Path, string(body))
		w.WriteHeader(status)
		_, _ = io.WriteString(w, res)
	}))
	t.Cleanup(server.Close)

	provider, err := newProvider(config.Config{
		MidtransServerKey:    "server-key",
		MidtransSignatureKey: "signature-key",
		MidtransSnapURL:      server.URL + "/",
		MidtransAPIURL:       server.URL + "/",
	})
	if err != nil {
		t.Fatal(err)
	}

	return provider
}

func TestMidtransNeedsSignatureKey(t *testing.T) {
	if _, err := newProvider(config.Config{MidtransServerKey: "server-key"}); err == nil {
		t.Error("no error")
	}
}

func TestMidtransCreatePayment(t *testing.T) {
	id := uuid.New()
	for method, want := range map[string]string{
		"qris": "other_qris", "bank_transfer": "bank_transfer", "ewallet": "gopay",
	} {
		var got snapRequest
		m := newTestMidtrans(t, func(call, body string) (int, string) {
			if call != "POST /snap/v1/transactions" {
				t.Errorf("called %s", call)
			}

			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Error(err)
			}

			return 201, `{"token":"tok","redirect_url":"https://pay.test/tok"}`
		})

		page, err := m.CreatePayment(t.Context(), Request{
			PaymentID: id,
			Amount:    15000,
			Method:    method,
			ReturnURL: "http://web.test/checkout/1",
			ExpiresAt: time.Now().Add(14*time.Minute + 50*time.Second),
		})
		if err != nil || page != (Page{Ref: "tok", URL: "https://pay.test/tok"}) {
			t.Fatalf("got %+v, %v", page, err)
		}

		if got.Transaction != (snapTransaction{OrderID: id.String(), GrossAmount: 15000}) ||
			len(got.EnabledPayments) != 1 || got.EnabledPayments[0] != want ||
			got.Callbacks.Finish != "http://web.test/checkout/1" {
			t.Errorf("%s: sent %+v", method, got)
		}

		start, err := time.Parse("2006-01-02 15:04:05 -0700", got.Expiry.StartTime)
		if err != nil || !strings.HasSuffix(got.Expiry.StartTime, " +0700") ||
			time.Since(start).Abs() > 5*time.Second || got.Expiry.Unit != "minutes" || got.Expiry.Duration != 14 {
			t.Errorf("expires %+v, %v", got.Expiry, err)
		}
	}
}

func TestMidtransCreatePaymentFails(t *testing.T) {
	for name, answer := range map[string]struct {
		status int
		body   string
	}{
		"refused":  {400, `{"error_messages":["order_id has already been taken"]}`},
		"no page":  {201, `{}`},
		"not JSON": {502, `<html>`},
	} {
		m := newTestMidtrans(t, func(string, string) (int, string) { return answer.status, answer.body })
		if _, err := m.CreatePayment(t.Context(), Request{Method: "qris"}); err == nil {
			t.Errorf("%s: no error", name)
		} else if strings.Contains(err.Error(), "server-key") {
			t.Errorf("%s: the error has the key: %v", name, err)
		}
	}
}

// notification signs what Midtrans sends for a payment of 15,000 rupiah.
func notification(orderID, code, status, fraud, amount string) string {
	sum := sha512.Sum512([]byte(orderID + code + amount + "signature-key"))
	body, _ := json.Marshal(map[string]any{
		"transaction_id": "tx", "transaction_status": status, "fraud_status": fraud, "order_id": orderID,
		"status_code": code, "gross_amount": amount, "signature_key": hex.EncodeToString(sum[:]),
		"va_numbers": []any{},
	})
	return string(body)
}

func TestMidtransParseEvent(t *testing.T) {
	m := newTestMidtrans(t, nil)
	id := uuid.New()
	for _, tt := range []struct{ code, status, fraud, want string }{
		{"200", "settlement", "accept", "succeeded"},
		{"200", "settlement", "", "succeeded"},
		{"200", "settlement", "deny", "settlement"},
		{"201", "settlement", "accept", "settlement"},
		{"201", "pending", "accept", "pending"},
		{"202", "deny", "accept", "failed"},
		{"202", "expire", "accept", "failed"},
		{"200", "cancel", "accept", "failed"},
		{"200", "refund", "accept", "pending"},
		{"200", "partial_refund", "accept", "pending"},
		{"200", "chargeback", "accept", "chargeback"},
	} {
		event, err := m.ParseEvent(nil, []byte(notification(id.String(), tt.code, tt.status, tt.fraud, "15000.00")))
		want := Event{
			ID:        "tx:" + tt.status + ":" + tt.fraud,
			PaymentID: id,
			Ref:       "tx",
			Status:    tt.want,
			Amount:    15000,
		}
		if err != nil || event != want {
			t.Errorf("%+v: got %+v, %v", tt, event, err)
		}
	}

	// The test button in the dashboard sends an order ID that is not ours.
	event, err := m.ParseEvent(nil, []byte(notification("payment_notif_test", "200", "settlement", "accept", "1.00")))
	if err != nil || event.PaymentID != uuid.Nil {
		t.Errorf("got %+v, %v", event, err)
	}
}

func TestMidtransParseEventRefuses(t *testing.T) {
	m := newTestMidtrans(t, nil)
	good := notification("order", "200", "settlement", "accept", "15000.00")
	for name, tt := range map[string]struct {
		body string
		want error
	}{
		"not JSON":     {`{`, ErrInvalidEvent},
		"no signature": {`{}`, ErrInvalidSignature},
		"other amount": {strings.Replace(good, "15000.00", "1.00", 1), ErrInvalidSignature},
		"other order":  {strings.Replace(good, `"order"`, `"other"`, 1), ErrInvalidSignature},
		"half rupiah":  {notification("order", "200", "settlement", "accept", "15000.50"), ErrInvalidEvent},
		"no status":    {notification("order", "200", "", "accept", "15000.00"), ErrInvalidEvent},
	} {
		if _, err := m.ParseEvent(nil, []byte(tt.body)); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestMidtransRefund(t *testing.T) {
	refund := Refund{ID: uuid.New(), Ref: "tx", Method: "qris", Amount: 700}
	for name, tt := range map[string]struct {
		refund, status string
		ok             bool
	}{
		"accepted":       {`{"status_code":"200"}`, "", true},
		"refused":        {`{"status_code":"412","status_message":"no"}`, "", false},
		"sent before":    {`{"status_code":"406"}`, `{"refunds":[{"refund_key":"` + refund.ID.String() + `"}]}`, true},
		"failed before":  {`{"status_code":"406"}`, `{"refunds":[{"refund_key":"other"}]}`, false},
		"no status code": {`{}`, "", false},
	} {
		m := newTestMidtrans(t, func(call, body string) (int, string) {
			if call == "GET /v2/tx/status" && tt.status != "" {
				return 200, tt.status
			}

			var got midtransRefund
			if err := json.Unmarshal([]byte(body), &got); err != nil || call != "POST /v2/tx/refund" ||
				got.Key != refund.ID.String() || got.Amount != 700 {
				t.Errorf("%s: called %s with %s", name, call, body)
			}

			return 200, tt.refund // also for errors
		})

		if err := m.Refund(t.Context(), refund); (err == nil) != tt.ok {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestMidtransCannotRefundBankTransfers(t *testing.T) {
	m := newTestMidtrans(t, func(call, _ string) (int, string) {
		t.Errorf("called %s", call)
		return 500, ""
	})
	if err := m.Refund(t.Context(), Refund{Method: "bank_transfer"}); !errors.Is(err, ErrRefundByHand) {
		t.Errorf("got %v", err)
	}
}
