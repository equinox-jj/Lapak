package access

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

type Repository struct {
	queries *db.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{queries: db.New(pool)}
}

func (r *Repository) grants(ctx context.Context, userID uuid.UUID) (grants, error) {
	rows, err := r.queries.ListUserPermissions(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list user permissions: %w", err)
	}

	g := make(grants, len(rows))
	for i, row := range rows {
		g[i] = grant{StoreID: row.StoreID, Permission: row.Code}
	}

	return g, nil
}

func (r *Repository) Permissions(ctx context.Context) ([]Permission, error) {
	rows, err := r.queries.ListPermissions(ctx)
	if err != nil {
		return nil, fmt.Errorf("list permissions: %w", err)
	}

	permissions := make([]Permission, len(rows))
	for i, row := range rows {
		permissions[i].Code = row.Code
		if row.Description != nil {
			permissions[i].Description = *row.Description
		}
	}

	return permissions, nil
}

func (r *Repository) Roles(ctx context.Context) ([]Role, error) {
	rows, err := r.queries.ListRoles(ctx)
	if err != nil {
		return nil, fmt.Errorf("list roles: %w", err)
	}

	roles := make([]Role, len(rows))
	for i, row := range rows {
		roles[i] = Role(row)
	}

	return roles, nil
}

// LockRole returns ErrRoleNotFound when there is no such role.
func (r *Repository) LockRole(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Role, error) {
	row, err := r.queries.WithTx(tx).LockRole(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Role{}, ErrRoleNotFound
	}
	if err != nil {
		return Role{}, fmt.Errorf("lock role: %w", err)
	}

	return Role(row), nil
}

// InsertRole returns ErrRoleCodeTaken when the code is in use.
func (r *Repository) InsertRole(ctx context.Context, tx pgx.Tx, in RoleInput) (uuid.UUID, error) {
	id, err := r.queries.WithTx(tx).InsertRole(ctx, db.InsertRoleParams{
		Code:  in.Code,
		Name:  in.Name,
		Scope: in.Scope,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.UUID{}, ErrRoleCodeTaken
	}
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("insert role: %w", err)
	}

	return id, nil
}

func (r *Repository) SetRoleName(ctx context.Context, tx pgx.Tx, id uuid.UUID, name string) error {
	if err := r.queries.WithTx(tx).SetRoleName(ctx, db.SetRoleNameParams{ID: id, Name: name}); err != nil {
		return fmt.Errorf("set role name: %w", err)
	}

	return nil
}

// SetRolePermissions replaces the permissions of a role.
func (r *Repository) SetRolePermissions(ctx context.Context, tx pgx.Tx, id uuid.UUID, codes []string) error {
	q := r.queries.WithTx(tx)
	if err := q.ClearRolePermissions(ctx, id); err != nil {
		return fmt.Errorf("clear role permissions: %w", err)
	}

	if err := q.AddRolePermissions(ctx, db.AddRolePermissionsParams{RoleID: id, Codes: codes}); err != nil {
		return fmt.Errorf("add role permissions: %w", err)
	}

	return nil
}

func (r *Repository) IsRoleInUse(ctx context.Context, tx pgx.Tx, id uuid.UUID) (bool, error) {
	used, err := r.queries.WithTx(tx).IsRoleInUse(ctx, id)
	if err != nil {
		return false, fmt.Errorf("check role use: %w", err)
	}

	return used, nil
}

func (r *Repository) DeleteRole(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if err := r.queries.WithTx(tx).DeleteRole(ctx, id); err != nil {
		return fmt.Errorf("delete role: %w", err)
	}

	return nil
}

// LockRoleManagers makes changes to who can manage roles take turns.
func (r *Repository) LockRoleManagers(ctx context.Context, tx pgx.Tx) error {
	if err := r.queries.WithTx(tx).LockRoleManagers(ctx); err != nil {
		return fmt.Errorf("lock role managers: %w", err)
	}

	return nil
}

// HasRoleManager reports whether an active user can manage roles.
func (r *Repository) HasRoleManager(ctx context.Context, tx pgx.Tx) (bool, error) {
	found, err := r.queries.WithTx(tx).HasRoleManager(ctx)
	if err != nil {
		return false, fmt.Errorf("find a role manager: %w", err)
	}

	return found, nil
}

func (r *Repository) AssignAdmin(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	n, err := r.queries.WithTx(tx).AssignPlatformRole(ctx, db.AssignPlatformRoleParams{
		UserID:   userID,
		RoleCode: "admin",
	})
	if err != nil {
		return fmt.Errorf("assign the admin role: %w", err)
	}

	if n == 0 {
		return errors.New("assign the admin role: it does not exist")
	}

	return nil
}

// AssignSeller reports false when the user already is the seller of the store.
func (r *Repository) AssignSeller(ctx context.Context, tx pgx.Tx, userID, storeID uuid.UUID) (bool, error) {
	n, err := r.queries.WithTx(tx).AssignSeller(ctx, db.AssignSellerParams{UserID: userID, StoreID: storeID})
	if err != nil {
		return false, fmt.Errorf("assign the seller role: %w", err)
	}

	return n > 0, nil
}

func (r *Repository) UserExists(ctx context.Context, tx pgx.Tx, id uuid.UUID) (bool, error) {
	found, err := r.queries.WithTx(tx).UserExists(ctx, id)
	if err != nil {
		return false, fmt.Errorf("find user: %w", err)
	}

	return found, nil
}

func (r *Repository) StoreExists(ctx context.Context, tx pgx.Tx, id uuid.UUID) (bool, error) {
	found, err := r.queries.WithTx(tx).StoreExists(ctx, id)
	if err != nil {
		return false, fmt.Errorf("find store: %w", err)
	}

	return found, nil
}

func (r *Repository) Assignments(ctx context.Context, tx pgx.Tx, userID uuid.UUID) ([]Assignment, error) {
	rows, err := r.queries.WithTx(tx).ListAssignments(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list assignments: %w", err)
	}

	assignments := make([]Assignment, len(rows))
	for i, row := range rows {
		assignments[i] = Assignment(row)
	}

	return assignments, nil
}

// InsertAssignment returns ErrRoleAssigned when the user already has the role.
func (r *Repository) InsertAssignment(ctx context.Context, tx pgx.Tx, a Assignment) (uuid.UUID, error) {
	id, err := r.queries.WithTx(tx).InsertUserRole(ctx, db.InsertUserRoleParams{
		UserID:  a.UserID,
		RoleID:  a.RoleID,
		StoreID: a.StoreID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.UUID{}, ErrRoleAssigned
	}
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("assign role: %w", err)
	}

	return id, nil
}

// DeleteAssignment returns the code and store of the removed role, or
// ErrAssignmentNotFound unless the user has this assignment.
func (r *Repository) DeleteAssignment(
	ctx context.Context,
	tx pgx.Tx,
	userID, id uuid.UUID,
) (code string, storeID *uuid.UUID, err error) {
	row, err := r.queries.WithTx(tx).DeleteUserRole(ctx, db.DeleteUserRoleParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, ErrAssignmentNotFound
	}
	if err != nil {
		return "", nil, fmt.Errorf("remove role: %w", err)
	}

	return row.Code, row.StoreID, nil
}
