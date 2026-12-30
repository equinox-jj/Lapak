package payment

import (
	"bytes"
	"context"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
)

const (
	methodQRIS         = "qris"
	methodBankTransfer = "bank_transfer"
	methodEwallet      = "ewallet"
)

// midtransMethods are the payment types that the page offers. GoPay is the only
// wallet, because it is unclear whether ShopeePay can refund one order of several.
var midtransMethods = map[string]string{
	methodQRIS:         "other_qris",
	methodBankTransfer: "bank_transfer", // virtual accounts of five banks
	methodEwallet:      "gopay",
}

// jakarta is the time zone that Midtrans expects.
var jakarta = time.FixedZone("WIB", 7*60*60)

type (
	// midtrans is the Provider that talks to Midtrans: Snap for the payment page
	// and the Core API for refunds. Its order ID is our payment ID.
	midtrans struct {
		snapURL      string
		apiURL       string
		serverKey    string
		signatureKey string
		client       *http.Client
	}

	snapRequest struct {
		Transaction     snapTransaction `json:"transaction_details"`
		EnabledPayments []string        `json:"enabled_payments"`
		Callbacks       snapCallbacks   `json:"callbacks"`
		Expiry          snapExpiry      `json:"expiry"`
	}

	snapTransaction struct {
		OrderID     string `json:"order_id"`
		GrossAmount int64  `json:"gross_amount"`
	}

	snapCallbacks struct {
		Finish string `json:"finish"`
	}

	snapExpiry struct {
		StartTime string `json:"start_time"`
		Unit      string `json:"unit"`
		Duration  int    `json:"duration"`
	}

	snapResponse struct {
		Token         string   `json:"token"`
		RedirectURL   string   `json:"redirect_url"`
		ErrorMessages []string `json:"error_messages"`
	}

	midtransRefund struct {
		Key    string `json:"refund_key"`
		Amount int64  `json:"amount"`
		Reason string `json:"reason"`
	}

	// midtransResult is the answer of the Core API. The status code in the body
	// counts, because errors can arrive with HTTP status 200.
	midtransResult struct {
		StatusCode    string `json:"status_code"`
		StatusMessage string `json:"status_message"`
		Refunds       []struct {
			Key string `json:"refund_key"`
		} `json:"refunds"`
	}

	midtransEvent struct {
		TransactionID     string `json:"transaction_id"`
		TransactionStatus string `json:"transaction_status"`
		FraudStatus       string `json:"fraud_status"` // not sent for every method
		OrderID           string `json:"order_id"`
		StatusCode        string `json:"status_code"`
		GrossAmount       string `json:"gross_amount"` // such as 10000.00
		SignatureKey      string `json:"signature_key"`
	}
)

func newMidtrans(cfg config.Config) (Provider, error) {
	if cfg.MidtransSignatureKey == "" {
		return nil, errors.New("MIDTRANS_SIGNATURE_KEY is required with MIDTRANS_SERVER_KEY")
	}

	return &midtrans{
		snapURL:      strings.TrimSuffix(cfg.MidtransSnapURL, "/"),
		apiURL:       strings.TrimSuffix(cfg.MidtransAPIURL, "/"),
		serverKey:    cfg.MidtransServerKey,
		signatureKey: cfg.MidtransSignatureKey,
		client:       &http.Client{Timeout: 10 * time.Second},
	}, nil
}

func (m *midtrans) Name() string { return "midtrans" }

func (m *midtrans) CreatePayment(ctx context.Context, req Request) (Page, error) {
	method, ok := midtransMethods[req.Method]
	if !ok {
		return Page{}, fmt.Errorf("midtrans has no method %q", req.Method)
	}

	// Whole minutes, rounded down, so that the page does not outlive the checkout.
	// Midtrans needs at least one; a payment in that minute can come late and is
	// refunded.
	now := time.Now()
	minutes := max(1, int(req.ExpiresAt.Sub(now)/time.Minute))

	var res snapResponse
	status, err := m.call(ctx, http.MethodPost, m.snapURL+"/snap/v1/transactions", snapRequest{
		Transaction:     snapTransaction{OrderID: req.PaymentID.String(), GrossAmount: req.Amount},
		EnabledPayments: []string{method},
		Callbacks:       snapCallbacks{Finish: req.ReturnURL},
		Expiry: snapExpiry{
			StartTime: now.In(jakarta).Format("2006-01-02 15:04:05 -0700"),
			Unit:      "minutes",
			Duration:  minutes,
		},
	}, &res)
	if err != nil {
		return Page{}, err
	}

	if status != http.StatusCreated || res.Token == "" || res.RedirectURL == "" {
		return Page{}, fmt.Errorf("midtrans gave no payment page: status %d, %q", status, res.ErrorMessages)
	}

	// The transaction has no ID until the customer chooses how to pay.
	return Page{Ref: res.Token, URL: res.RedirectURL}, nil
}

func (m *midtrans) ParseEvent(_ http.Header, body []byte) (Event, error) {
	var event midtransEvent
	if err := json.Unmarshal(body, &event); err != nil {
		return Event{}, ErrInvalidEvent
	}

	sum := sha512.Sum512([]byte(event.OrderID + event.StatusCode + event.GrossAmount + m.signatureKey))
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(event.SignatureKey)) != 1 {
		return Event{}, ErrInvalidSignature
	}

	amount, err := strconv.ParseInt(strings.TrimSuffix(event.GrossAmount, ".00"), 10, 64)
	if err != nil || event.TransactionID == "" || event.TransactionStatus == "" {
		return Event{}, ErrInvalidEvent
	}

	id, _ := uuid.Parse(event.OrderID)
	return Event{
		// Midtrans numbers no events. One status of a transaction is one event.
		ID:        event.TransactionID + ":" + event.TransactionStatus + ":" + event.FraudStatus,
		PaymentID: id,
		Ref:       event.TransactionID,
		Status:    event.status(),
		Amount:    amount,
	}, nil
}

// status returns the value of payments.status. What it does not know, such as a
// chargeback, stays as it is, so that someone looks at it.
func (e midtransEvent) status() string {
	switch e.TransactionStatus {
	case "settlement":
		// The signature covers the status code but not the status.
		if e.StatusCode == "200" && (e.FraudStatus == "" || e.FraudStatus == "accept") {
			return statusSucceeded
		}
	case "deny", "cancel", "expire", "failure":
		return statusFailed
	case "pending", "refund", "partial_refund": // the refunds are our own
		return statusPending
	}

	return e.TransactionStatus
}

func (m *midtrans) Refund(ctx context.Context, refund Refund) error {
	if refund.Method == methodBankTransfer {
		return ErrRefundByHand
	}

	url := m.apiURL + "/v2/" + refund.Ref

	var res midtransResult
	_, err := m.call(ctx, http.MethodPost, url+"/refund", midtransRefund{
		Key:    refund.ID.String(),
		Amount: refund.Amount,
		Reason: "Order cancelled",
	}, &res)
	if err != nil {
		return err
	}

	switch res.StatusCode {
	case "200":
		return nil
	case "406": // the key was used before, so see whether that worked
		var found midtransResult
		if _, err := m.call(ctx, http.MethodGet, url+"/status", nil, &found); err != nil {
			return err
		}

		for _, r := range found.Refunds {
			if r.Key == refund.ID.String() {
				return nil
			}
		}
	}

	return fmt.Errorf("midtrans refused the refund: %s %s", res.StatusCode, res.StatusMessage)
}

// call sends in as JSON, unless that is nil, and decodes the response into out.
func (m *midtrans) call(ctx context.Context, method, url string, in, out any) (status int, err error) {
	var body []byte
	if in != nil {
		if body, err = json.Marshal(in); err != nil {
			return 0, fmt.Errorf("encode request: %w", err)
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(m.serverKey, "")
	res, err := m.client.Do(req)
	if err != nil {
		return 0, err
	}

	defer res.Body.Close()

	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return 0, fmt.Errorf("midtrans answered %s: %w", res.Status, err)
	}

	return res.StatusCode, nil
}
