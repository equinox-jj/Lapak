package access

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/platform/audit"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const maxRoleNameLen = 100

var roleCode = regexp.MustCompile(`^[a-z][a-z0-9_]{1,49}$`)

type Service struct {
	pool  *pgxpool.Pool
	repo  *Repository
	cache *cache
}

func NewService(pool *pgxpool.Pool, repo *Repository, c *cache) *Service {
	return &Service{pool: pool, repo: repo, cache: c}
}

// Authorize checks a permission for a store, or for the platform when storeID
// is nil.
func (s *Service) Authorize(ctx context.Context, userID uuid.UUID, permission string, storeID *uuid.UUID) error {
	g, err := s.cache.grants(ctx, userID, s.repo.grants)
	if err != nil {
		return err
	}

	return g.check(permission, storeID)
}

func (s *Service) Permissions(ctx context.Context) ([]Permission, error) {
	return s.repo.Permissions(ctx)
}

func (s *Service) Roles(ctx context.Context) ([]Role, error) {
	return s.repo.Roles(ctx)
}

func (s *Service) CreateRole(ctx context.Context, actorID uuid.UUID, in RoleInput) (Role, error) {
	var v validate.Fields
	if !roleCode.MatchString(in.Code) {
		v.Add(apperr.Field{
			Name:    "code",
			Code:    "INVALID_FORMAT",
			Message: "Must be 2 to 50 small letters, digits or underscores, starting with a letter.",
		})
	}
	if in.Scope != ScopePlatform && in.Scope != ScopeStore {
		v.Add(apperr.Field{Name: "scope", Code: "INVALID_FORMAT", Message: "Must be platform or store."})
	}

	if err := s.checkRole(ctx, &v, &in); err != nil {
		return Role{}, err
	}

	role := Role{Code: in.Code, Name: in.Name, Scope: in.Scope, Permissions: in.Permissions}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if role.ID, err = s.repo.InsertRole(ctx, tx, in); err != nil {
			return err
		}

		if err := s.repo.SetRolePermissions(ctx, tx, role.ID, in.Permissions); err != nil {
			return err
		}

		return audit.Write(ctx, tx, roleEntry("role.create", actorID, role.ID, nil, &role))
	})
	if err != nil {
		return Role{}, err
	}

	return role, nil
}

// UpdateRole replaces the name and permissions. System roles can change too, as
// long as someone can still manage roles.
func (s *Service) UpdateRole(ctx context.Context, actorID, id uuid.UUID, in RoleInput) (Role, error) {
	if err := s.checkRole(ctx, &validate.Fields{}, &in); err != nil {
		return Role{}, err
	}

	var role Role
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var before Role
		err := s.KeepRoleManager(ctx, tx, func() error {
			var err error
			if before, err = s.repo.LockRole(ctx, tx, id); err != nil {
				return err
			}

			if err := s.repo.SetRoleName(ctx, tx, id, in.Name); err != nil {
				return err
			}

			return s.repo.SetRolePermissions(ctx, tx, id, in.Permissions)
		})
		if err != nil {
			return err
		}

		role = before
		role.Name, role.Permissions = in.Name, in.Permissions
		return audit.Write(ctx, tx, roleEntry("role.update", actorID, id, &before, &role))
	})
	if err != nil {
		return Role{}, err
	}

	s.cache.clear(ctx)
	return role, nil
}

// DeleteRole refuses system roles and roles in use, so nobody loses access and
// the cache stays correct.
func (s *Service) DeleteRole(ctx context.Context, actorID, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, err := s.repo.LockRole(ctx, tx, id)
		if err != nil {
			return err
		}

		if role.IsSystem {
			return ErrSystemRole
		}

		used, err := s.repo.IsRoleInUse(ctx, tx, id)
		if err != nil {
			return err
		}

		if used {
			return ErrRoleInUse
		}

		if err := s.repo.DeleteRole(ctx, tx, id); err != nil {
			return err
		}

		return audit.Write(ctx, tx, roleEntry("role.delete", actorID, id, &role, nil))
	})
}

// KeepRoleManager runs a change, and returns ErrLastAdmin when that leaves no
// active user who can manage roles (BR-ACC-8). Such changes take turns.
func (s *Service) KeepRoleManager(ctx context.Context, tx pgx.Tx, change func() error) error {
	if err := s.repo.LockRoleManagers(ctx, tx); err != nil {
		return err
	}

	if err := change(); err != nil {
		return err
	}

	found, err := s.repo.HasRoleManager(ctx, tx)
	if err != nil {
		return err
	}

	if !found {
		return ErrLastAdmin
	}

	return nil
}

// checkRole cleans the name and permissions, and returns every problem in v and
// in them at once.
func (s *Service) checkRole(ctx context.Context, v *validate.Fields, in *RoleInput) error {
	in.Name = strings.TrimSpace(in.Name)
	v.Text("name", in.Name, maxRoleNameLen)

	if in.Permissions == nil { // left out, which must not mean "remove them all"
		v.Add(apperr.Field{Name: "permissions", Code: "REQUIRED", Message: "This field is required."})
	}

	known, err := s.repo.Permissions(ctx)
	if err != nil {
		return err
	}

	codes := slices.Clone(in.Permissions)
	slices.Sort(codes)
	in.Permissions = slices.Compact(codes)
	for _, code := range in.Permissions {
		if !slices.ContainsFunc(known, func(p Permission) bool { return p.Code == code }) {
			v.Add(apperr.Field{
				Name:    "permissions",
				Code:    "UNKNOWN_PERMISSION",
				Message: "Contains a permission that does not exist.",
			})
			break
		}
	}

	return v.Err()
}

// roleEntry describes a change to a role. A nil role did not or does not exist.
func roleEntry(action string, actorID, id uuid.UUID, before, after *Role) audit.Entry {
	entry := audit.Entry{ActorID: &actorID, Action: action, EntityType: "role", EntityID: id.String()}
	if before != nil {
		entry.Before = auditedRole(*before)
	}

	if after != nil {
		entry.After = auditedRole(*after)
	}

	return entry
}

func auditedRole(r Role) map[string]any {
	return map[string]any{"code": r.Code, "name": r.Name, "scope": r.Scope, "permissions": r.Permissions}
}
