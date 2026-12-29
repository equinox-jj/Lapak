package access

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/platform/audit"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

// Assignments returns the roles of a user.
func (s *Service) Assignments(ctx context.Context, userID uuid.UUID) ([]Assignment, error) {
	var assignments []Assignment
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		found, err := s.repo.UserExists(ctx, tx, userID)
		if err != nil {
			return err
		}

		if !found {
			return ErrUserNotFound
		}

		assignments, err = s.repo.Assignments(ctx, tx, userID)
		return err
	})
	if err != nil {
		return nil, err
	}

	return assignments, nil
}

// AssignRole gives a user a role: a store role for one store, a platform role
// for none (BR-ACC-7).
func (s *Service) AssignRole(ctx context.Context, actorID uuid.UUID, a Assignment) (Assignment, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		found, err := s.repo.UserExists(ctx, tx, a.UserID)
		if err != nil {
			return err
		}

		if !found {
			return ErrUserNotFound
		}

		// The lock keeps the role from being deleted meanwhile.
		role, err := s.repo.LockRole(ctx, tx, a.RoleID)
		if err != nil {
			return err
		}

		if err := s.checkStore(ctx, tx, role, a.StoreID); err != nil {
			return err
		}

		a.RoleCode, a.RoleName = role.Code, role.Name
		if a.ID, err = s.repo.InsertAssignment(ctx, tx, a); err != nil {
			return err
		}

		return audit.Write(ctx, tx, audit.Entry{
			ActorID:    &actorID,
			Action:     "user.assign_role",
			EntityType: "user",
			EntityID:   a.UserID.String(),
			After:      auditedAssignment(role.Code, a.StoreID),
		})
	})
	if err != nil {
		return Assignment{}, err
	}

	s.cache.clear(ctx)
	return a, nil
}

// GrantSeller gives a user the seller role for a store, in the transaction that
// approves the store (BR-CAT-2). Call ClearCache after the commit. A nil actor is
// the system.
func (s *Service) GrantSeller(
	ctx context.Context,
	tx pgx.Tx,
	actorID *uuid.UUID,
	userID, storeID uuid.UUID,
) error {
	added, err := s.repo.AssignSeller(ctx, tx, userID, storeID)
	if err != nil || !added {
		return err
	}

	return audit.Write(ctx, tx, audit.Entry{
		ActorID:    actorID,
		Action:     "user.assign_role",
		EntityType: "user",
		EntityID:   userID.String(),
		After:      auditedAssignment("seller", &storeID),
	})
}

// ClearCache makes a committed GrantSeller apply on the next request.
func (s *Service) ClearCache(ctx context.Context) { s.cache.clear(ctx) }

// RemoveRole refuses to leave nobody who can manage roles (BR-ACC-8).
func (s *Service) RemoveRole(ctx context.Context, actorID, userID, assignmentID uuid.UUID) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.repo.LockRoleManagers(ctx, tx); err != nil {
			return err
		}

		code, storeID, err := s.repo.DeleteAssignment(ctx, tx, userID, assignmentID)
		if err != nil {
			return err
		}

		if err := s.checkRoleManagerLeft(ctx, tx); err != nil {
			return err
		}

		return audit.Write(ctx, tx, audit.Entry{
			ActorID:    &actorID,
			Action:     "user.remove_role",
			EntityType: "user",
			EntityID:   userID.String(),
			Before:     auditedAssignment(code, storeID),
		})
	})
	if err != nil {
		return err
	}

	s.cache.clear(ctx)
	return nil
}

func (s *Service) checkStore(ctx context.Context, tx pgx.Tx, role Role, storeID *uuid.UUID) error {
	var v validate.Fields
	switch {
	case role.Scope == ScopePlatform && storeID != nil:
		v.Add(apperr.Field{Name: "storeId", Code: "NOT_ALLOWED", Message: "A platform role has no store."})
	case role.Scope == ScopeStore && storeID == nil:
		v.Add(apperr.Field{Name: "storeId", Code: "REQUIRED", Message: "Choose the store this role is for."})
	case storeID != nil:
		found, err := s.repo.StoreExists(ctx, tx, *storeID)
		if err != nil {
			return err
		}

		if !found {
			return ErrStoreNotFound
		}
	}

	return v.Err()
}

func auditedAssignment(roleCode string, storeID *uuid.UUID) map[string]any {
	changes := map[string]any{"role": roleCode}
	if storeID != nil {
		changes["storeId"] = storeID
	}

	return changes
}
