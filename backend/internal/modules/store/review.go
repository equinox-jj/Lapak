package store

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/platform/audit"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const maxReasonLen = 500

// transition is what an admin action does to a store.
type transition struct {
	from, to    string
	needsReason bool
}

var transitions = map[string]transition{
	"approve":   {from: statusPending, to: statusApproved},
	"reject":    {from: statusPending, to: statusRejected, needsReason: true},
	"suspend":   {from: statusApproved, to: statusSuspended, needsReason: true},
	"reinstate": {from: statusSuspended, to: statusApproved},
}

// List returns one page of all stores and whether there are more.
func (s *Service) List(ctx context.Context, f Filter, limit int) ([]Store, bool, error) {
	stores, err := s.repo.List(ctx, f, limit+1)
	if err != nil {
		return nil, false, err
	}

	if len(stores) > limit {
		return stores[:limit], true, nil
	}

	return stores, false, nil
}

// Review performs an admin action on a store. Approval gives the owner the
// seller role (BR-CAT-2), which stays while the store is suspended.
func (s *Service) Review(ctx context.Context, actorID, id uuid.UUID, action, reason string) (Store, error) {
	t, ok := transitions[action]
	if !ok {
		return Store{}, ErrUnknownAction
	}

	reason = strings.TrimSpace(reason)

	var v validate.Fields
	v.OptionalMultilineText("reason", reason, maxReasonLen)
	if t.needsReason && reason == "" {
		v.Add(apperr.Field{Name: "reason", Code: "REQUIRED", Message: "This field is required."})
	}
	if err := v.Err(); err != nil {
		return Store{}, err
	}

	store, found, err := s.repo.Get(ctx, id)
	if err != nil {
		return Store{}, err
	}

	if !found {
		return Store{}, ErrStoreNotFound
	}

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var changed bool
		store, changed, err = s.repo.SetStatus(ctx, tx, id, t.from, t.to, reason)
		if err != nil {
			return err
		}

		if !changed {
			return ErrWrongStatus
		}

		if action == "approve" {
			if err := s.access.GrantSeller(ctx, tx, actorID, store.OwnerID, id); err != nil {
				return err
			}
		}

		after := map[string]any{"status": t.to}
		if reason != "" {
			after["reason"] = reason
		}

		return audit.Write(ctx, tx, audit.Entry{
			ActorID:    &actorID,
			Action:     "store." + action,
			EntityType: "store",
			EntityID:   id.String(),
			Before:     map[string]any{"status": t.from},
			After:      after,
		})
	})
	if err != nil {
		return Store{}, err
	}

	if action == "approve" {
		s.access.ClearCache(ctx)
	}

	return store, nil
}
