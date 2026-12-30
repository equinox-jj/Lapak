package catalog

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/platform/audit"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const maxBlockReasonLen = 500

// AllProducts returns one page of the products of every store and whether there
// are more. The limit must be valid; v holds problems found while reading the
// query.
func (s *Service) AllProducts(
	ctx context.Context,
	v *validate.Fields,
	query *string,
	f ProductFilter,
	limit int,
) ([]StoredProduct, bool, error) {
	query = cleanQuery(v, query)
	if err := v.Err(); err != nil {
		return nil, false, err
	}

	products, err := s.repo.AllProducts(ctx, query, f, limit+1)
	if err != nil {
		return nil, false, err
	}

	if len(products) > limit {
		return products[:limit], true, nil
	}

	return products, false, nil
}

// BlockProduct takes a product out of the catalog, whatever its status. Only an
// admin can undo it (BR-CAT-7).
func (s *Service) BlockProduct(ctx context.Context, actorID, id uuid.UUID, reason string) error {
	reason = strings.TrimSpace(reason)

	var v validate.Fields
	v.MultilineText("reason", reason, maxBlockReasonLen)
	if err := v.Err(); err != nil {
		return err
	}

	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		before, err := s.repo.LockProductStatus(ctx, tx, id)
		if err != nil {
			return err
		}

		if before == statusBlocked {
			return ErrAlreadyBlocked
		}

		if err := s.repo.SetProductBlock(ctx, tx, id, statusBlocked, &reason); err != nil {
			return err
		}

		return audit.Write(ctx, tx, audit.Entry{
			ActorID:    &actorID,
			Action:     "product.block",
			EntityType: "product",
			EntityID:   id.String(),
			Before:     map[string]any{"status": before},
			After:      map[string]any{"status": statusBlocked, "reason": reason},
		})
	})
}

// UnblockProduct makes the product a draft. It does not go straight back to the
// catalog, because the seller may have changed what publishing needs.
func (s *Service) UnblockProduct(ctx context.Context, actorID, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		before, err := s.repo.LockProductStatus(ctx, tx, id)
		if err != nil {
			return err
		}

		if before != statusBlocked {
			return ErrNotBlocked
		}

		if err := s.repo.SetProductBlock(ctx, tx, id, statusDraft, nil); err != nil {
			return err
		}

		return audit.Write(ctx, tx, audit.Entry{
			ActorID:    &actorID,
			Action:     "product.unblock",
			EntityType: "product",
			EntityID:   id.String(),
			Before:     map[string]any{"status": statusBlocked},
			After:      map[string]any{"status": statusDraft},
		})
	})
}
