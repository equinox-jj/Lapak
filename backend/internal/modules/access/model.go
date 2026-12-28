package access

import (
	"slices"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

var (
	ErrForbidden     = apperr.New("FORBIDDEN", "Your account can't do this.")
	ErrStoreNotFound = apperr.New("STORE_NOT_FOUND", "This store does not exist.")
	ErrRoleNotFound  = apperr.New("ROLE_NOT_FOUND", "This role does not exist.")
	ErrRoleCodeTaken = apperr.New("CONFLICT", "Another role has this code.")
	ErrRoleInUse     = apperr.New("ROLE_IN_USE", "Users still have this role. Remove it from them first.")
	ErrSystemRole    = apperr.New("CONFLICT", "System roles cannot be deleted.")
	ErrLastAdmin     = apperr.New("CONFLICT", "At least one active user must be able to manage roles.")
)

const (
	ScopePlatform = "platform"
	ScopeStore    = "store"
)

type (
	Permission struct {
		Code        string
		Description string // may be empty
	}

	Role struct {
		ID          uuid.UUID
		Code        string
		Name        string
		Scope       string
		IsSystem    bool
		Permissions []string
	}

	// RoleInput creates a role. An update ignores the code and scope.
	RoleInput struct {
		Code        string
		Name        string
		Scope       string
		Permissions []string
	}

	// grant is one permission of a user, for one store or the platform.
	grant struct {
		StoreID    *uuid.UUID `json:"s,omitempty"` // nil for the platform
		Permission string     `json:"p"`
	}

	grants []grant
)

// check decides whether the grants allow an action on a store, or on the
// platform when storeID is nil. Neither kind of role counts for the other: a
// seller's voucher:manage must not reach the platform's vouchers.
func (g grants) check(permission string, storeID *uuid.UUID) error {
	if !slices.ContainsFunc(g, func(g grant) bool { return g.Permission == permission }) {
		return ErrForbidden
	}

	allowed := slices.ContainsFunc(g, func(g grant) bool {
		if g.Permission != permission || (g.StoreID == nil) != (storeID == nil) {
			return false
		}

		return storeID == nil || *g.StoreID == *storeID
	})

	switch {
	case allowed:
		return nil
	case storeID != nil:
		return ErrStoreNotFound // does not reveal that the store exists
	default:
		return ErrForbidden
	}
}
