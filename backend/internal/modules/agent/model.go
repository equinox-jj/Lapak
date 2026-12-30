package agent

import (
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

// The scopes of BR-AGT-1.
const (
	scopeCatalog = "catalog:read"
	scopeCart    = "cart:write"
	scopeDraft   = "checkout:draft"
)

var (
	ErrTokenNotFound    = apperr.New("AGENT_TOKEN_NOT_FOUND", "This agent token does not exist or has already ended.")
	ErrUnauthorized     = apperr.New("UNAUTHORIZED", "This agent token is wrong, expired or revoked.")
	ErrTokenRequired    = apperr.New("UNAUTHORIZED", "Send an agent token.")
	ErrAccountSuspended = apperr.New("ACCOUNT_SUSPENDED", "This account is suspended.")
	ErrForbidden        = apperr.New("AGENT_FORBIDDEN", "Assistants cannot do this. The user must do it.")

	scopes = []string{scopeCatalog, scopeCart, scopeDraft}
)

type (
	// Token is what the user sees. The secret is shown only once.
	Token struct {
		ID        uuid.UUID
		Name      string
		Scopes    []string
		ExpiresAt time.Time
		CreatedAt time.Time
	}

	Input struct {
		Name   string
		Scopes []string
		Days   int
	}

	// Access is what is stored about a secret.
	Access struct {
		UserID     uuid.UUID
		UserStatus string
		Scopes     []string
		Active     bool // neither expired nor revoked
	}
)

func missingScope(scope string) error {
	return apperr.New("AGENT_FORBIDDEN", "This agent token does not have the scope "+scope+".")
}
