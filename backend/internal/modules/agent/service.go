package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const (
	// secretPrefix tells agent tokens from access tokens, and helps tools that look
	// for leaked secrets.
	secretPrefix = "lapak_agent_" //nolint:gosec // only the start, which is no secret

	maxNameLen = 100
	maxDays    = 90 // BR-AGT-3
)

type Service struct{ repo *Repository }

func NewService(repo *Repository) *Service { return &Service{repo: repo} }

func (s *Service) Tokens(ctx context.Context, userID uuid.UUID) ([]Token, error) {
	return s.repo.Active(ctx, userID)
}

// Create returns the token and its secret, of which only a hash is stored.
func (s *Service) Create(ctx context.Context, userID uuid.UUID, in Input) (Token, string, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Scopes = slices.Compact(slices.Sorted(slices.Values(in.Scopes)))
	if err := in.check(); err != nil {
		return Token{}, "", err
	}

	secret := secretPrefix + rand.Text()
	token, err := s.repo.Insert(ctx, userID, in, hash(secret))
	return token, secret, err
}

func (s *Service) Revoke(ctx context.Context, userID, id uuid.UUID) error {
	return s.repo.Revoke(ctx, userID, id)
}

// Authenticate returns the user behind a secret and what it may do. It reads the
// token each time, so revoking takes effect at once.
func (s *Service) Authenticate(ctx context.Context, secret string) (Access, error) {
	a, err := s.repo.Access(ctx, hash(secret))
	if err != nil {
		return Access{}, err
	}

	switch {
	case a.UserStatus == "suspended":
		return Access{}, ErrAccountSuspended
	case a.UserStatus != "active" || !a.Active:
		return Access{}, ErrUnauthorized
	}

	return a, nil
}

func (in Input) check() error {
	var v validate.Fields
	v.Text("name", in.Name, maxNameLen)
	if len(in.Scopes) == 0 {
		v.Add(apperr.Field{Name: "scopes", Code: "REQUIRED", Message: "Choose at least one."})
	}

	if slices.ContainsFunc(in.Scopes, func(scope string) bool { return !slices.Contains(scopes, scope) }) {
		v.Add(apperr.Field{
			Name:    "scopes",
			Code:    "INVALID_FORMAT",
			Message: "Must be catalog:read, cart:write or checkout:draft.",
		})
	}

	if in.Days < 1 || in.Days > maxDays {
		v.Add(apperr.Field{Name: "expiresInDays", Code: "OUT_OF_RANGE", Message: "Must be from 1 to 90."})
	}

	return v.Err()
}

// hash needs no salt or slow function: secrets are random, unlike passwords.
func hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}
