package payment

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

type (
	Repository struct{ queries *db.Queries }

	// storedRefund is a refund with what the provider needs to know.
	storedRefund struct {
		Refund
		Provider string
		IsSent   bool
	}
)

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{queries: db.New(pool)} }

// Insert adds a pending payment. It reports false when the ID is taken.
func (r *Repository) Insert(ctx context.Context, tx pgx.Tx, provider string, p Payment) (bool, error) {
	_, err := r.queries.WithTx(tx).InsertPayment(ctx, db.InsertPaymentParams{
		ID:         p.ID,
		CheckoutID: p.CheckoutID,
		Provider:   provider,
		Method:     p.Method,
		Amount:     p.Amount,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("insert payment: %w", err)
	}

	return true, nil
}

// Payment reports false when it does not exist or belongs to another provider.
func (r *Repository) Payment(ctx context.Context, tx pgx.Tx, provider string, id uuid.UUID) (Payment, bool, error) {
	row, err := r.queries.WithTx(tx).GetPayment(ctx, db.GetPaymentParams{ID: id, Provider: provider})
	if errors.Is(err, pgx.ErrNoRows) {
		return Payment{}, false, nil
	}
	if err != nil {
		return Payment{}, false, fmt.Errorf("get payment: %w", err)
	}

	return Payment{
		ID:         row.ID,
		CheckoutID: row.CheckoutID,
		UserID:     row.UserID,
		Method:     row.Method,
		Amount:     row.Amount,
		Status:     row.Status,
		URL:        row.PaymentUrl,
	}, true, nil
}

func (r *Repository) SetPage(ctx context.Context, id uuid.UUID, page Page) error {
	err := r.queries.SetPaymentPage(ctx, db.SetPaymentPageParams{ID: id, ProviderRef: page.Ref, PaymentUrl: page.URL})
	if err != nil {
		return fmt.Errorf("set payment page: %w", err)
	}

	return nil
}

func (r *Repository) Fail(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if err := r.queries.WithTx(tx).FailPayment(ctx, id); err != nil {
		return fmt.Errorf("fail payment: %w", err)
	}

	return nil
}

// Receive records that the money arrived. The status is succeeded or refunded.
func (r *Repository) Receive(ctx context.Context, tx pgx.Tx, id uuid.UUID, status, ref string) error {
	err := r.queries.WithTx(tx).ReceivePayment(ctx, db.ReceivePaymentParams{ID: id, Status: status, ProviderRef: ref})
	if err != nil {
		return fmt.Errorf("receive payment: %w", err)
	}

	return nil
}

// InsertEvent reports false for an event that was handled before.
func (r *Repository) InsertEvent(
	ctx context.Context,
	tx pgx.Tx,
	provider, eventID string,
	payload []byte,
) (id int64, isNew bool, err error) {
	id, err = r.queries.WithTx(tx).InsertWebhookEvent(ctx, db.InsertWebhookEventParams{
		Provider: provider,
		EventID:  eventID,
		Payload:  payload,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("insert webhook event: %w", err)
	}

	return id, true, nil
}

// FinishEvent marks the event as processed, or saves its problem when there is
// one.
func (r *Repository) FinishEvent(ctx context.Context, tx pgx.Tx, id int64, problem string) error {
	arg := db.FinishWebhookEventParams{ID: id}
	if problem != "" {
		arg.Problem = &problem
	}

	if err := r.queries.WithTx(tx).FinishWebhookEvent(ctx, arg); err != nil {
		return fmt.Errorf("finish webhook event: %w", err)
	}

	return nil
}

// InsertRefunds gives all money of the payment back and returns the refunds.
func (r *Repository) InsertRefunds(ctx context.Context, tx pgx.Tx, paymentID uuid.UUID) ([]uuid.UUID, error) {
	ids, err := r.queries.WithTx(tx).InsertRefunds(ctx, paymentID)
	if err != nil {
		return nil, fmt.Errorf("insert refunds: %w", err)
	}

	return ids, nil
}

// InsertOrderRefund gives back what was paid for one order.
func (r *Repository) InsertOrderRefund(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) (uuid.UUID, error) {
	id, err := r.queries.WithTx(tx).InsertOrderRefund(ctx, orderID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert refund of order %s: %w", orderID, err)
	}

	return id, nil
}

func (r *Repository) Refund(ctx context.Context, id uuid.UUID) (storedRefund, error) {
	row, err := r.queries.GetRefund(ctx, id)
	if err != nil {
		return storedRefund{}, fmt.Errorf("get refund: %w", err)
	}

	return storedRefund{
		Refund:   Refund{ID: row.ID, Ref: row.ProviderRef, Method: row.Method, Amount: row.Amount},
		Provider: row.Provider,
		IsSent:   row.Status == statusSucceeded,
	}, nil
}

func (r *Repository) FinishRefund(ctx context.Context, id uuid.UUID) error {
	if err := r.queries.FinishRefund(ctx, id); err != nil {
		return fmt.Errorf("finish refund: %w", err)
	}

	return nil
}
