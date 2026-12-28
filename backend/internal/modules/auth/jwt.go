package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
)

const (
	accessTTL = 15 * time.Minute
	issuer    = "lapak"
)

// signer creates and checks access tokens.
type signer struct {
	secret []byte
}

func newSigner(cfg config.Config) (*signer, error) {
	if len(cfg.JWTSecret) < 32 {
		return nil, errors.New("JWT_SECRET must have at least 32 characters")
	}

	return &signer{secret: []byte(cfg.JWTSecret)}, nil
}

type claims struct {
	jwt.RegisteredClaims
	SessionID uuid.UUID `json:"sid"`
}

func (s *signer) sign(userID, sessionID uuid.UUID, now time.Time) (string, error) {
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   userID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(accessTTL)),
		},
		SessionID: sessionID,
	}).SignedString(s.secret)
	if err != nil {
		return "", fmt.Errorf("sign access token: %w", err)
	}

	return token, nil
}

// sessionID returns the session a valid token belongs to.
func (s *signer) sessionID(token string) (uuid.UUID, error) {
	var c claims
	_, err := jwt.ParseWithClaims(token, &c,
		func(*jwt.Token) (any, error) { return s.secret, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(issuer),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return uuid.UUID{}, ErrUnauthorized
	}

	return c.SessionID, nil
}
