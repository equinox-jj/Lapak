package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/paysandbox"
	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/signature"
)

// sandbox is the Provider that talks to cmd/paysandbox.
type sandbox struct {
	url    string
	secret string
	client *http.Client
}

func newSandbox(cfg config.Config) (Provider, error) {
	if cfg.PaymentURL == "" {
		return nil, errors.New("PAYMENT_URL is required")
	}

	if len(cfg.PaymentSecret) < 32 {
		return nil, errors.New("PAYMENT_SECRET must have at least 32 characters")
	}

	return &sandbox{
		url:    strings.TrimSuffix(cfg.PaymentURL, "/"),
		secret: cfg.PaymentSecret,
		client: &http.Client{Timeout: 10 * time.Second},
	}, nil
}

func (s *sandbox) Name() string { return "sandbox" }

func (s *sandbox) CreatePayment(ctx context.Context, req Request) (Page, error) {
	var res paysandbox.PaymentResponse
	err := s.post(ctx, "/payments", paysandbox.PaymentRequest{
		Reference: req.PaymentID.String(),
		Amount:    req.Amount,
		Method:    req.Method,
		ReturnURL: req.ReturnURL,
	}, &res)
	if err != nil {
		return Page{}, err
	}

	if res.ID == "" || res.URL == "" {
		return Page{}, errors.New("the sandbox gave no payment page")
	}

	return Page{Ref: res.ID, URL: res.URL}, nil
}

func (s *sandbox) ParseEvent(header http.Header, body []byte) (Event, error) {
	if !signature.Valid(s.secret, header.Get(signature.Header), body, time.Now()) {
		return Event{}, ErrInvalidSignature
	}

	var event paysandbox.Event
	if err := json.Unmarshal(body, &event); err != nil || event.ID == "" {
		return Event{}, ErrInvalidEvent
	}

	id, _ := uuid.Parse(event.Reference)
	return Event{
		ID:        event.ID,
		PaymentID: id,
		Ref:       event.PaymentID,
		Status:    event.Status,
		Amount:    event.Amount,
	}, nil
}

func (s *sandbox) Refund(ctx context.Context, refund Refund) error {
	return s.post(ctx, "/refunds", paysandbox.RefundRequest{
		ID:        refund.ID.String(),
		PaymentID: refund.Ref,
		Amount:    refund.Amount,
	}, nil)
}

// post decodes the response into out, unless that is nil.
func (s *sandbox) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("encode %s request: %w", path, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url+path, bytes.NewReader(body))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(signature.Header, signature.Sign(s.secret, body, time.Now()))
	res, err := s.client.Do(req)
	if err != nil {
		return err
	}

	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the sandbox answered %s to %s", res.Status, path)
	}

	if out == nil {
		return nil
	}

	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("decode %s response: %w", path, err)
	}

	return nil
}
