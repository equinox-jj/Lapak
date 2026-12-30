package payment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
)

// newRefundHandler sends refunds to the provider. A repeat is safe, because the
// provider refunds each ID once.
func newRefundHandler(repo *Repository, provider Provider) outbox.Handler {
	return outbox.Handler{Topic: topicRefund, Handle: func(ctx context.Context, e outbox.Event) error {
		var event refundRequested
		if err := json.Unmarshal(e.Payload, &event); err != nil {
			return fmt.Errorf("decode refund request: %w", err)
		}

		refund, err := repo.Refund(ctx, event.RefundID)
		if err != nil || refund.IsSent {
			return err
		}

		if refund.Provider != provider.Name() {
			return fmt.Errorf("refund %s belongs to provider %s", refund.ID, refund.Provider)
		}

		err = provider.Refund(ctx, refund.Refund)
		if errors.Is(err, ErrRefundByHand) { // stays pending until someone did it
			slog.ErrorContext(ctx, "refund must be transferred by hand",
				"refundId", refund.ID, "provider", refund.Provider, "ref", refund.Ref, "amount", refund.Amount)
			return nil
		}
		if err != nil {
			return fmt.Errorf("refund %s: %w", refund.ID, err)
		}

		return repo.FinishRefund(ctx, refund.ID)
	}}
}
