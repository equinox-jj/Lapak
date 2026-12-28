package auth

import (
	"context"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

const (
	maxEmailLen    = 254
	minPasswordLen = 10
	maxPasswordLen = 128
	maxNameLen     = 100
)

type Service struct {
	pool   *pgxpool.Pool
	repo   *Repository
	signer *signer
	// dummyHash is checked when there is no account, so that login takes the
	// same time and does not reveal which emails exist.
	dummyHash string
}

func NewService(pool *pgxpool.Pool, repo *Repository, s *signer) *Service {
	return &Service{pool: pool, repo: repo, signer: s, dummyHash: hashPassword("")}
}

// Register creates a customer and queues their verification email.
func (s *Service) Register(ctx context.Context, in RegisterInput) (User, error) {
	in.Email = strings.TrimSpace(in.Email)
	in.FullName = strings.TrimSpace(in.FullName)
	if err := in.validate(); err != nil {
		return User{}, err
	}
	hash := hashPassword(in.Password) // slow, so before the transaction

	var user User
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if user, err = s.repo.InsertUser(ctx, tx, in.Email, hash, in.FullName); err != nil {
			return err
		}
		if err := s.repo.AssignPlatformRole(ctx, tx, user.ID, "customer"); err != nil {
			return err
		}
		return s.repo.InsertEvent(ctx, tx, TopicUserRegistered, UserRegistered{UserID: user.ID})
	})
	if err != nil {
		return User{}, err
	}
	return user, nil
}

// VerifyEmail confirms the address of the token's owner.
func (s *Service) VerifyEmail(ctx context.Context, token string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		userID, err := s.repo.UseToken(ctx, tx, purposeVerifyEmail, hashToken(token))
		if err != nil {
			return err
		}
		return s.repo.SetEmailVerified(ctx, tx, userID)
	})
}

func (in RegisterInput) validate() error {
	var fields []apperr.Field
	add := func(name, code, message string) {
		fields = append(fields, apperr.Field{Name: name, Code: code, Message: message})
	}

	switch {
	case in.Email == "":
		add("email", "REQUIRED", "Enter your email address.")
	case len(in.Email) > maxEmailLen:
		add("email", "TOO_LONG", "Must be at most 254 characters.")
	case !isEmail(in.Email):
		add("email", "INVALID_FORMAT", "Must be a valid email address.")
	}

	switch n := utf8.RuneCountInString(in.Password); {
	case n == 0:
		add("password", "REQUIRED", "Enter a password.")
	case n < minPasswordLen:
		add("password", "TOO_SHORT", "Must be at least 10 characters.")
	case n > maxPasswordLen:
		add("password", "TOO_LONG", "Must be at most 128 characters.")
	}

	switch {
	case in.FullName == "":
		add("fullName", "REQUIRED", "Enter your name.")
	case utf8.RuneCountInString(in.FullName) > maxNameLen:
		add("fullName", "TOO_LONG", "Must be at most 100 characters.")
	case strings.ContainsFunc(in.FullName, unicode.IsControl):
		add("fullName", "INVALID_FORMAT", "Must not contain control characters.")
	}

	if len(fields) > 0 {
		return apperr.Validation(fields...)
	}
	return nil
}

func isEmail(s string) bool {
	addr, err := mail.ParseAddress(s)
	return err == nil && addr.Address == s // refuses "Name <a@b.c>"
}
