package auth

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const maxAvatarURLLen = 500

func (s *Service) Profile(ctx context.Context, userID uuid.UUID) (Profile, error) {
	return s.repo.Profile(ctx, userID)
}

// EmailVerified reports false for users who are no longer active too.
func (s *Service) EmailVerified(ctx context.Context, userID uuid.UUID) (bool, error) {
	user, found, err := s.repo.ActiveUser(ctx, userID)
	return found && user.EmailVerified, err
}

// EmailVerifiedTx is EmailVerified for callers that are in a transaction.
func (s *Service) EmailVerifiedTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (bool, error) {
	user, found, err := s.repo.ActiveUserTx(ctx, tx, userID)
	return found && user.EmailVerified, err
}

func (s *Service) UpdateProfile(ctx context.Context, userID uuid.UUID, in ProfileChanges) (Profile, error) {
	var v validate.Fields
	if in.FullName != nil {
		name := strings.TrimSpace(*in.FullName)
		v.Text("fullName", name, maxNameLen)
		in.FullName = &name
	}
	if in.Phone != nil {
		phone := cleanPhone(*in.Phone)
		v.OptionalPhone("phone", phone)
		in.Phone = &phone
	}
	if in.AvatarURL != nil {
		avatar := strings.TrimSpace(*in.AvatarURL)
		v.OptionalURL("avatarUrl", avatar, maxAvatarURLLen)
		in.AvatarURL = &avatar
	}

	if err := v.Err(); err != nil {
		return Profile{}, err
	}

	if err := s.repo.UpdateProfile(ctx, userID, in); err != nil {
		return Profile{}, err
	}

	return s.repo.Profile(ctx, userID)
}

func (s *Service) Devices(ctx context.Context, userID uuid.UUID) ([]Device, error) {
	return s.repo.ActiveDevices(ctx, userID)
}

func (s *Service) RevokeDevice(ctx context.Context, userID, sessionID uuid.UUID) error {
	return s.repo.RevokeOwnSession(ctx, userID, sessionID)
}

// cleanPhone removes the spaces and dashes people type in phone numbers.
func cleanPhone(s string) string { return strings.NewReplacer(" ", "", "-", "").Replace(s) }
