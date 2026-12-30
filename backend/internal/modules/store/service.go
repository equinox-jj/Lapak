package store

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/slug"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const (
	maxNameLen        = 60
	maxDescriptionLen = 1000
	maxLogoURLLen     = 500
)

type (
	// Accounts is the part of the auth module that stores need.
	Accounts interface {
		EmailVerified(ctx context.Context, userID uuid.UUID) (bool, error)

		// EnsureAccount returns the account with these credentials, creating it
		// if the address is free.
		EnsureAccount(ctx context.Context, email, password, fullName string) (uuid.UUID, error)
	}

	// Access is the part of the access module that stores need.
	Access interface {
		Authorize(ctx context.Context, userID uuid.UUID, permission string, storeID *uuid.UUID) error

		// GrantSeller runs in the caller's transaction. ClearCache must follow
		// the commit. A nil actor is the system.
		GrantSeller(ctx context.Context, tx pgx.Tx, actorID *uuid.UUID, userID, storeID uuid.UUID) error
		ClearCache(ctx context.Context)
	}

	Service struct {
		pool     *pgxpool.Pool
		repo     *Repository
		accounts Accounts
		access   Access
	}
)

func NewService(pool *pgxpool.Pool, repo *Repository, accounts Accounts, access Access) *Service {
	return &Service{pool: pool, repo: repo, accounts: accounts, access: access}
}

// Create opens a store that waits for approval (BR-ACC-2, BR-CAT-1).
func (s *Service) Create(ctx context.Context, userID uuid.UUID, name, description string) (Store, error) {
	verified, err := s.accounts.EmailVerified(ctx, userID)
	if err != nil {
		return Store{}, err
	}

	if !verified {
		return Store{}, ErrEmailNotVerified
	}

	name, description = strings.TrimSpace(name), strings.TrimSpace(description)

	var v validate.Fields
	v.Text("name", name, maxNameLen)
	v.OptionalMultilineText("description", description, maxDescriptionLen)
	if err := v.Err(); err != nil {
		return Store{}, err
	}

	var store Store
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		store, err = s.repo.Insert(ctx, tx, userID, name, makeSlug(name), description)
		return err
	})
	if err != nil {
		return Store{}, err
	}

	return store, nil
}

// ListMine returns the stores a user owns or has a role in.
func (s *Service) ListMine(ctx context.Context, userID uuid.UUID) ([]Store, error) {
	return s.repo.ListByUser(ctx, userID)
}

// Approved returns the store that anyone may see, or ErrStoreNotFound.
func (s *Service) Approved(ctx context.Context, storeSlug string) (Store, error) {
	if !slug.Valid(storeSlug) {
		return Store{}, ErrStoreNotFound
	}

	return s.repo.Approved(ctx, storeSlug)
}

// IsApproved reports whether the store exists and may sell (BR-CAT-2).
func (s *Service) IsApproved(ctx context.Context, id uuid.UUID) (bool, error) {
	store, _, err := s.repo.Get(ctx, id)
	return store.Status == statusApproved, err
}

// StoreOf returns the store that the user with this email owns, and reports
// false when there is none.
func (s *Service) StoreOf(ctx context.Context, email string) (uuid.UUID, bool, error) {
	return s.repo.StoreOf(ctx, strings.TrimSpace(email))
}

func (s *Service) Update(ctx context.Context, userID, id uuid.UUID, in Changes) (Store, error) {
	if err := s.authorize(ctx, userID, id); err != nil {
		return Store{}, err
	}

	var (
		v       validate.Fields
		newSlug *string
	)

	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		v.Text("name", name, maxNameLen)
		in.Name, newSlug = &name, new(makeSlug(name))
	}
	if in.Description != nil {
		description := strings.TrimSpace(*in.Description)
		v.OptionalMultilineText("description", description, maxDescriptionLen)
		in.Description = &description
	}
	if in.LogoURL != nil {
		logo := strings.TrimSpace(*in.LogoURL)
		v.OptionalURL("logoUrl", logo, maxLogoURLLen)
		in.LogoURL = &logo
	}

	if err := v.Err(); err != nil {
		return Store{}, err
	}

	return s.repo.Update(ctx, id, in, newSlug)
}

// Resubmit asks for approval again after a rejection.
func (s *Service) Resubmit(ctx context.Context, userID, id uuid.UUID) (Store, error) {
	if err := s.authorize(ctx, userID, id); err != nil {
		return Store{}, err
	}

	return s.repo.Resubmit(ctx, id)
}

// authorize lets the owner manage a store that is not approved yet. The seller
// role comes with approval (BR-CAT-2), and from then on only the role counts.
func (s *Service) authorize(ctx context.Context, userID, id uuid.UUID) error {
	store, found, err := s.repo.Get(ctx, id)
	if err != nil {
		return err
	}

	if store.OwnerID == userID && (store.Status == statusPending || store.Status == statusRejected) {
		return nil
	}

	// Before the check below, so that a refusal does not show whether the store
	// exists.
	if err := s.access.Authorize(ctx, userID, "store:manage", &id); err != nil {
		return err
	}

	if !found {
		return ErrStoreNotFound
	}

	return nil
}

// makeSlug falls back to a random one for names without Latin letters.
func makeSlug(name string) string {
	if s := slug.Make(name); s != "" {
		return s
	}

	return "store-" + uuid.NewString()[:8]
}
