package payment

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/modules/checkout"
	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/idempotency"
	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
)

type (
	// Checkouts is the part of the checkout module that payment needs. Whoever
	// changes a payment locks its checkout first, so payments of one checkout
	// take turns with each other, with cancelling and with expiry.
	Checkouts interface {
		Lock(ctx context.Context, tx pgx.Tx, userID, id uuid.UUID) (checkout.Locked, error)
		MarkPaid(ctx context.Context, tx pgx.Tx, userID, id uuid.UUID) error
	}

	Service struct {
		pool      *pgxpool.Pool
		repo      *Repository
		checkouts Checkouts
		provider  Provider
		webURL    string
	}
)

func NewService(
	pool *pgxpool.Pool,
	repo *Repository,
	checkouts Checkouts,
	provider Provider,
	cfg config.Config,
) (*Service, error) {
	if cfg.WebURL == "" {
		return nil, errors.New("WEB_URL is required")
	}

	return &Service{
		pool:      pool,
		repo:      repo,
		checkouts: checkouts,
		provider:  provider,
		webURL:    strings.TrimSuffix(cfg.WebURL, "/"),
	}, nil
}

// Pay starts a payment and returns the page where the customer pays. The same key
// gives the same payment. idempotency.Runner does not fit here, because the
// provider must be called outside a transaction. When that call fails, the
// payment stays without a page and a repeat of the request asks for it again.
func (s *Service) Pay(ctx context.Context, userID, checkoutID, key uuid.UUID, method string) (Payment, error) {
	p, err := s.prepare(ctx, Payment{
		ID:         uuid.NewSHA1(userID, key[:]),
		CheckoutID: checkoutID,
		UserID:     userID,
		Method:     method,
		Status:     statusPending,
	})
	if err != nil || p.URL != "" {
		return p, err
	}

	page, err := s.provider.CreatePayment(ctx, Request{
		PaymentID: p.ID,
		Amount:    p.Amount,
		Method:    p.Method,
		ReturnURL: s.webURL + "/checkout/" + p.CheckoutID.String(),
		ExpiresAt: p.ExpiresAt,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create payment at the provider", "error", err, "paymentId", p.ID)
		return Payment{}, ErrProvider
	}

	if err := s.repo.SetPage(ctx, p.ID, page); err != nil {
		return Payment{}, err
	}

	p.URL = page.URL
	return p, nil
}

// prepare returns the payment that an earlier request with the same key added, or
// adds it.
func (s *Service) prepare(ctx context.Context, want Payment) (Payment, error) {
	var p Payment
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		locked, err := s.checkouts.Lock(ctx, tx, want.UserID, want.CheckoutID)
		if err != nil {
			return err
		}

		found, ok, err := s.repo.Payment(ctx, tx, s.provider.Name(), want.ID)
		if err != nil {
			return err
		}

		if ok && (found.CheckoutID != want.CheckoutID || found.Method != want.Method) {
			return idempotency.ErrMismatch
		}

		if ok && found.URL != "" {
			p = found
			return nil
		}

		if !locked.IsPending() || locked.IsLate {
			return ErrNotPayable
		}

		if ok {
			p = found
			p.ExpiresAt = locked.ExpiresAt
			return nil
		}

		p = want
		p.ExpiresAt = locked.ExpiresAt
		p.Amount = locked.Total
		inserted, err := s.repo.Insert(ctx, tx, s.provider.Name(), p)
		if err == nil && !inserted { // the key was just used for another checkout
			return idempotency.ErrMismatch
		}

		return err
	})
	if err != nil {
		return Payment{}, err
	}

	return p, nil
}

// HandleWebhook applies what the provider reports. The event and its changes
// share a transaction: an event that fails is not saved, and the provider sends
// it again. An event that makes no sense is saved with its problem, because
// sending it again would not help.
func (s *Service) HandleWebhook(ctx context.Context, provider string, header http.Header, body []byte) error {
	if provider != s.provider.Name() {
		return ErrProviderNotFound
	}

	event, err := s.provider.ParseEvent(header, body)
	if err != nil {
		return err
	}

	var problem string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		id, isNew, err := s.repo.InsertEvent(ctx, tx, provider, event.ID, body)
		if err != nil || !isNew {
			return err
		}

		if problem, err = s.apply(ctx, tx, event); err != nil {
			return err
		}

		return s.repo.FinishEvent(ctx, tx, id, problem)
	})
	if err != nil {
		return err
	}

	if problem != "" {
		slog.ErrorContext(ctx, "payment event needs attention",
			"problem", problem, "provider", provider, "eventId", event.ID, "paymentId", event.PaymentID)
	}

	return nil
}

// apply returns the problem of an event that it cannot use.
func (s *Service) apply(ctx context.Context, tx pgx.Tx, event Event) (problem string, err error) {
	p, ok, err := s.repo.Payment(ctx, tx, s.provider.Name(), event.PaymentID)
	if err != nil {
		return "", err
	}

	if !ok {
		return "unknown payment", nil
	}

	locked, err := s.checkouts.Lock(ctx, tx, p.UserID, p.CheckoutID)
	if err != nil {
		return "", err
	}

	// Again, because it can have changed before the lock.
	if p, _, err = s.repo.Payment(ctx, tx, s.provider.Name(), event.PaymentID); err != nil {
		return "", err
	}

	switch {
	case event.Status == statusPending:
		return "", nil
	case event.Status == statusFailed:
		return "", s.repo.Fail(ctx, tx, p.ID)
	case event.Status != statusSucceeded:
		return "unknown status", nil
	case event.Amount != p.Amount: // BR-PAY-5
		return "wrong amount", nil
	case p.Status == statusSucceeded || p.Status == statusRefunded:
		return "", nil // another event reported the same money
	case locked.IsPending():
		if err := s.repo.Receive(ctx, tx, p.ID, statusSucceeded, event.Ref); err != nil {
			return "", err
		}

		return "", s.checkouts.MarkPaid(ctx, tx, p.UserID, p.CheckoutID)
	default:
		return "", s.giveBack(ctx, tx, p.ID, event.Ref)
	}
}

// giveBack refunds money for a checkout that expired, was cancelled or was paid
// before (BR-PAY-6, BR-PAY-7).
func (s *Service) giveBack(ctx context.Context, tx pgx.Tx, paymentID uuid.UUID, ref string) error {
	if err := s.repo.Receive(ctx, tx, paymentID, statusRefunded, ref); err != nil {
		return err
	}

	ids, err := s.repo.InsertRefunds(ctx, tx, paymentID)
	if err != nil {
		return err
	}

	for _, id := range ids {
		if err := outbox.Write(ctx, tx, topicRefund, refundRequested{RefundID: id}); err != nil {
			return err
		}
	}

	return nil
}

// RefundOrder is for other modules, in their transaction. It gives back what was
// paid for one order, so the caller must make sure to do it once (BR-ORD-6). The
// worker sends it to the provider.
func (s *Service) RefundOrder(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) error {
	id, err := s.repo.InsertOrderRefund(ctx, tx, orderID)
	if err != nil {
		return err
	}

	return outbox.Write(ctx, tx, topicRefund, refundRequested{RefundID: id})
}
