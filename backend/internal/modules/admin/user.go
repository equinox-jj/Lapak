package admin

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/platform/audit"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const maxUserQueryLen = 100

// Values of users.status that admins can set.
const (
	userActive    = "active"
	userSuspended = "suspended"
)

var (
	ErrUserNotFound = apperr.New("USER_NOT_FOUND", "This user does not exist.")
	ErrSuspendSelf  = apperr.New("CONFLICT", "You cannot suspend yourself.")
)

type (
	User struct {
		ID            uuid.UUID
		Email         string
		FullName      string
		EmailVerified bool
		Status        string
		CreatedAt     time.Time
	}

	// RoleManagers keeps somebody who can manage roles.
	RoleManagers interface {
		// KeepRoleManager runs a change, and returns an error when that leaves no
		// active user who can manage roles.
		KeepRoleManager(ctx context.Context, tx pgx.Tx, change func() error) error
	}
)

// Users returns one page, newest first, and whether there are more. An empty q
// matches everyone; beforeID is the last user of the previous page, or nil.
func (s *Service) Users(ctx context.Context, q string, beforeID *uuid.UUID, limit int) ([]User, bool, error) {
	q = strings.TrimSpace(q)

	var v validate.Fields
	v.OptionalText("q", q, maxUserQueryLen)
	if err := v.Err(); err != nil {
		return nil, false, err
	}

	users, err := s.repo.Users(ctx, q, beforeID, limit+1)
	if err != nil {
		return nil, false, err
	}

	if len(users) > limit {
		return users[:limit], true, nil
	}

	return users, false, nil
}

// SetUserStatus suspends or reinstates a user. Suspending ends their sessions
// and agent tokens (BR-ACC-5), which stay ended after a reinstatement.
func (s *Service) SetUserStatus(ctx context.Context, actorID, userID uuid.UUID, status string) (User, error) {
	if status != userActive && status != userSuspended {
		return User{}, apperr.Validation(apperr.Field{
			Name:    "status",
			Code:    "INVALID_FORMAT",
			Message: "Must be active or suspended.",
		})
	}

	if status == userSuspended && userID == actorID {
		return User{}, ErrSuspendSelf
	}

	var user User
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		change := func() error {
			var err error
			user, err = s.setUserStatus(ctx, tx, actorID, userID, status)
			return err
		}

		if status == userActive {
			return change()
		}

		return s.roles.KeepRoleManager(ctx, tx, change)
	})
	if err != nil {
		return User{}, err
	}

	return user, nil
}

func (s *Service) setUserStatus(
	ctx context.Context,
	tx pgx.Tx,
	actorID, userID uuid.UUID,
	status string,
) (User, error) {
	user, err := s.repo.LockUser(ctx, tx, userID)
	if err != nil || user.Status == status {
		return user, err
	}

	// Before ending the sessions: a login in progress now fails or is ended too.
	if err := s.repo.SetUserStatus(ctx, tx, userID, status); err != nil {
		return User{}, err
	}

	action := "user.reinstate"
	if status == userSuspended {
		action = "user.suspend"
		if err := s.repo.RevokeAccess(ctx, tx, userID); err != nil {
			return User{}, err
		}
	}

	before := user.Status
	user.Status = status
	return user, audit.Write(ctx, tx, audit.Entry{
		ActorID:    &actorID,
		Action:     action,
		EntityType: "user",
		EntityID:   userID.String(),
		Before:     map[string]any{"status": before},
		After:      map[string]any{"status": status},
	})
}
