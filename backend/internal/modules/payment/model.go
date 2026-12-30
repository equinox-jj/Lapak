package payment

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

var (
	ErrNotPayable = apperr.New("CONFLICT", "This checkout can no longer be paid.")
	ErrProvider   = apperr.New("PAYMENT_PROVIDER_ERROR",
		"The payment provider does not answer. Try again in a moment.")
	ErrProviderNotFound = apperr.New("PROVIDER_NOT_FOUND", "This payment provider does not exist.")
	ErrInvalidSignature = apperr.New("INVALID_SIGNATURE", "The signature is not valid for this body.")
	ErrInvalidEvent     = apperr.New("BAD_REQUEST", "The body is not an event of this provider.")
)

// ErrRefundByHand is returned by a Provider that cannot send this money back.
var ErrRefundByHand = errors.New("the provider cannot refund this payment method")

// Values of payments.status.
const (
	statusPending   = "pending"
	statusSucceeded = "succeeded"
	statusFailed    = "failed"
	statusRefunded  = "refunded"
)

// topicRefund asks the worker to send one refund to the provider.
const topicRefund = "payment.refund_requested"

type (
	// Provider moves the money. Every call can be repeated with the same IDs and
	// has its effect once.
	Provider interface {
		Name() string // in payments.provider and the URL of the webhook

		CreatePayment(ctx context.Context, req Request) (Page, error)

		// ParseEvent returns ErrInvalidSignature for a webhook that the provider did
		// not send.
		ParseEvent(header http.Header, body []byte) (Event, error)

		// Refund returns ErrRefundByHand when someone has to transfer the money.
		Refund(ctx context.Context, refund Refund) error
	}

	Request struct {
		PaymentID uuid.UUID
		Amount    int64 // rupiah, as all amounts
		Method    string
		ReturnURL string // where the customer goes after paying
		ExpiresAt time.Time
	}

	// Page is where the customer pays.
	Page struct {
		Ref string // the provider's own ID of the payment
		URL string
	}

	// Event is a verified webhook.
	Event struct {
		ID        string
		PaymentID uuid.UUID // zero when the reference is not one of ours
		Ref       string
		Status    string // succeeded, failed, or pending when it changes nothing
		Amount    int64
	}

	Refund struct {
		ID     uuid.UUID
		Ref    string // of the payment
		Method string
		Amount int64
	}

	Payment struct {
		ID         uuid.UUID
		CheckoutID uuid.UUID
		UserID     uuid.UUID
		Method     string
		Amount     int64
		Status     string
		URL        string    // empty until the provider answered
		ExpiresAt  time.Time // of the checkout, only set when there is no URL yet
	}

	refundRequested struct {
		RefundID uuid.UUID `json:"refundId"`
	}
)
