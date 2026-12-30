package auth

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const (
	googleKeysTTL   = time.Hour
	googleKeysRetry = 10 * time.Second // also after an unknown key, which anyone can send
	maxGoogleKeys   = 1 << 20          // bytes
)

type (
	// google checks the ID tokens that Google gives to the apps.
	google struct {
		clientID string
		keysURL  string
		client   *http.Client

		mu      sync.Mutex
		keys    map[string]*rsa.PublicKey // by key ID
		keysErr error                     // of the last fetch
		fetched time.Time                 // the last fetch, also when it failed
	}

	googleClaims struct {
		jwt.RegisteredClaims
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
	}
)

func newGoogle(cfg config.Config) *google {
	return &google{
		clientID: cfg.GoogleClientID,
		keysURL:  cfg.GoogleKeysURL,
		client:   &http.Client{Timeout: 5 * time.Second},
	}
}

// account returns who a valid ID token is for.
func (g *google) account(ctx context.Context, idToken string) (GoogleAccount, error) {
	if g.clientID == "" { // an empty audience would not be checked
		return GoogleAccount{}, ErrGoogleUnavailable
	}

	var c googleClaims
	_, err := jwt.ParseWithClaims(idToken, &c,
		func(t *jwt.Token) (any, error) {
			id, _ := t.Header["kid"].(string)
			return g.key(ctx, id)
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodRS256.Alg()}),
		jwt.WithAudience(g.clientID),
		jwt.WithExpirationRequired(),
	)
	if errors.Is(err, ErrGoogleUnavailable) {
		return GoogleAccount{}, ErrGoogleUnavailable
	}

	isGoogle := c.Issuer == "https://accounts.google.com" || c.Issuer == "accounts.google.com"
	if err != nil || !isGoogle || c.Subject == "" || !validate.IsEmail(c.Email) {
		return GoogleAccount{}, ErrGoogleFailed
	}

	if !c.EmailVerified {
		return GoogleAccount{}, ErrGoogleUnverified
	}

	return GoogleAccount{Subject: c.Subject, Email: c.Email, Name: c.Name}, nil
}

// key returns the public key with this ID. Google replaces its keys regularly.
func (g *google) key(ctx context.Context, id string) (*rsa.PublicKey, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	key, found := g.keys[id]
	if age := time.Since(g.fetched); age > googleKeysTTL || !found && age > googleKeysRetry {
		// Others use the keys too, so they must arrive even if this client leaves.
		g.keys, g.keysErr = g.fetchKeys(context.WithoutCancel(ctx))
		g.fetched = time.Now()
		if g.keysErr != nil {
			slog.ErrorContext(ctx, "cannot get the keys of Google", "error", g.keysErr)
		}

		key, found = g.keys[id]
	}

	switch {
	case g.keysErr != nil:
		return nil, ErrGoogleUnavailable
	case !found:
		return nil, ErrGoogleFailed
	}

	return key, nil
}

func (g *google) fetchKeys(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.keysURL, nil)
	if err != nil {
		return nil, fmt.Errorf("request keys: %w", err)
	}

	res, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request keys: %w", err)
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("request keys: got %s", res.Status)
	}

	var set struct {
		Keys []struct{ Kid, Kty, N, E string }
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, res.Body, maxGoogleKeys)).Decode(&set); err != nil {
		return nil, fmt.Errorf("decode keys: %w", err)
	}

	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		n, nErr := base64.RawURLEncoding.DecodeString(k.N)
		e, eErr := base64.RawURLEncoding.DecodeString(k.E)
		if k.Kty != "RSA" || nErr != nil || eErr != nil || len(e) > 4 {
			continue
		}

		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}

	if len(keys) == 0 {
		return nil, errors.New("decode keys: there are none")
	}

	return keys, nil
}
