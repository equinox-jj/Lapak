// Package paysandbox is a payment provider that moves no money. It has a payment
// page, sends signed webhooks and accepts refunds, as real providers do. It keeps
// everything in memory.
package paysandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/equinox-jj/Lapak/backend/internal/signature"
)

// Results of a payment.
const (
	Succeeded = "succeeded"
	Failed    = "failed"
)

const (
	maxBody  = 1 << 16
	attempts = 6 // of one webhook, waiting 1, 2, 4, 8 and 16 seconds in between
)

type (
	Config struct {
		Secret     string // shared with the API, signs requests both ways
		PublicURL  string // of this server, for browsers
		WebhookURL string
	}

	// PaymentRequest is the signed body of POST /payments. The same reference
	// gives the same payment again.
	PaymentRequest struct {
		Reference string `json:"reference"`
		Amount    int64  `json:"amount"`
		Method    string `json:"method"`
		ReturnURL string `json:"returnUrl"`
	}

	PaymentResponse struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}

	// RefundRequest is the signed body of POST /refunds. The same ID refunds only
	// once.
	RefundRequest struct {
		ID        string `json:"id"`
		PaymentID string `json:"paymentId"`
		Amount    int64  `json:"amount"`
	}

	// Event is the signed body of a webhook.
	Event struct {
		ID        string `json:"event_id"`
		Reference string `json:"reference"` // from the PaymentRequest
		PaymentID string `json:"payment_id"`
		Status    string `json:"status"`
		Amount    int64  `json:"amount"`
	}

	Server struct {
		http.Handler
		cfg    Config
		client *http.Client
		ctx    context.Context
		cancel context.CancelFunc
		wg     sync.WaitGroup

		mu          sync.Mutex
		payments    map[string]*payment // by ID
		byReference map[string]*payment
	}

	payment struct {
		PaymentRequest
		ID     string
		Status string // empty until the customer decides
	}
)

func New(cfg Config) *Server {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		cfg:         cfg,
		client:      &http.Client{Timeout: 10 * time.Second},
		ctx:         ctx,
		cancel:      cancel,
		payments:    map[string]*payment{},
		byReference: map[string]*payment{},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /payments", s.create)
	mux.HandleFunc("POST /refunds", s.refund)
	mux.HandleFunc("GET /pay/{id}", s.page)
	mux.HandleFunc("POST /pay/{id}", s.decide)
	s.Handler = mux
	return s
}

// Close gives up on webhooks that did not arrive.
func (s *Server) Close() {
	s.cancel()
	s.wg.Wait()
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var req PaymentRequest
	if !s.decode(w, r, &req) {
		return
	}

	if req.Reference == "" || req.Amount < 1 {
		http.Error(w, "reference and amount are required", http.StatusUnprocessableEntity)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	p, ok := s.byReference[req.Reference]
	if !ok {
		p = &payment{PaymentRequest: req, ID: "pay_" + rand.Text()}
		s.payments[p.ID], s.byReference[req.Reference] = p, p
	}

	writeJSON(w, PaymentResponse{ID: p.ID, URL: strings.TrimSuffix(s.cfg.PublicURL, "/") + "/pay/" + p.ID})
}

// refund also accepts payments it does not know, because it forgets them when it
// restarts.
func (s *Server) refund(w http.ResponseWriter, r *http.Request) {
	var req RefundRequest
	if !s.decode(w, r, &req) {
		return
	}

	slog.InfoContext(r.Context(), "refunded", "refundId", req.ID, "paymentId", req.PaymentID, "amount", req.Amount)
	writeJSON(w, struct {
		Status string `json:"status"`
	}{Succeeded})
}

var page = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Simulated payment</title>
<style>
body { font: 18px system-ui; max-width: 24em; margin: 3em auto; padding: 0 1em }
button { font: inherit; padding: .6em 1em }
</style>
<h1>Simulated payment</h1>
<p>No real money moves.</p>
<p>Amount: <strong>Rp{{.Amount}}</strong><br>Method: {{.Method}}</p>
{{if .Status}}<p>This payment has {{.Status}}. <a href="{{.ReturnURL}}">Return to the shop</a></p>
{{else}}<form method="post">
<button name="status" value="succeeded">Pay</button>
<button name="status" value="failed">Let it fail</button>
</form>{{end}}
</html>
`))

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	p, ok := s.payments[r.PathValue("id")]
	if !ok {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := page.Execute(w, p); err != nil {
		slog.WarnContext(r.Context(), "write payment page", "error", err)
	}
}

// decide is the customer's click. Only the first one counts.
func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
	status := r.PostFormValue("status")
	if status != Succeeded && status != Failed {
		http.Error(w, "unknown status", http.StatusUnprocessableEntity)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	p, ok := s.payments[r.PathValue("id")]
	if !ok {
		http.NotFound(w, r)
		return
	}

	if p.Status == "" {
		p.Status = status
		event := Event{
			ID:        "evt_" + rand.Text(),
			Reference: p.Reference,
			PaymentID: p.ID,
			Status:    status,
			Amount:    p.Amount,
		}
		s.wg.Go(func() { s.deliver(event) })
	}

	http.Redirect(w, r, p.ReturnURL, http.StatusSeeOther)
}

// deliver sends the webhook until the API answers with 200.
func (s *Server) deliver(event Event) {
	wait := time.Second
	for attempt := 1; ; attempt++ {
		err := s.send(event)
		if err == nil {
			return
		}

		slog.Warn("webhook failed", "eventId", event.ID, "attempt", attempt, "error", err)
		if attempt == attempts {
			return
		}

		select {
		case <-s.ctx.Done():
			return
		case <-time.After(wait):
			wait *= 2
		}
	}
}

func (s *Server) send(event Event) error {
	body, err := json.Marshal(event)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(s.ctx, http.MethodPost, s.cfg.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(signature.Header, signature.Sign(s.cfg.Secret, body, time.Now()))
	res, err := s.client.Do(req)
	if err != nil {
		return err
	}

	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the API answered %s", res.Status)
	}

	return nil
}

// decode reports false after refusing a request that the API did not sign.
func (s *Server) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		http.Error(w, "cannot read the body", http.StatusBadRequest)
		return false
	}

	if !signature.Valid(s.cfg.Secret, r.Header.Get(signature.Header), body, time.Now()) {
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return false
	}

	if err := json.Unmarshal(body, v); err != nil {
		http.Error(w, "not valid JSON", http.StatusBadRequest)
		return false
	}

	return true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("write response", "error", err)
	}
}
