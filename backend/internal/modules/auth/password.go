package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

// OWASP's recommended minimum for Argon2id. The parameters are stored with each
// hash, so raising them does not break existing passwords.
const (
	argonMemory  = 19 * 1024 // KiB
	argonTime    = 2
	argonThreads = 1
	argonSaltLen = 16
	argonKeyLen  = 32
)

// hashWait is how long a request waits for its turn to hash.
const hashWait = 5 * time.Second

// hashSlots limits how many passwords are hashed at once. Each takes 19 MiB and a
// core, so many logins together could otherwise use up the server. Half of the cores
// stay free for other requests.
var hashSlots = make(chan struct{}, max(1, runtime.GOMAXPROCS(0)/2))

// deriveKey is Argon2id after waiting for a slot. It returns SERVICE_UNAVAILABLE
// when that takes too long.
func deriveKey(
	ctx context.Context,
	password string,
	salt []byte,
	passes, memory uint32,
	threads uint8,
) ([]byte, error) {
	timeout := time.NewTimer(hashWait)
	defer timeout.Stop()

	select {
	case hashSlots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timeout.C:
		return nil, apperr.New("SERVICE_UNAVAILABLE", "Try again in a moment.")
	}

	defer func() { <-hashSlots }()

	return argon2.IDKey([]byte(password), salt, passes, memory, threads, argonKeyLen), nil
}

// hashPassword returns an Argon2id hash in PHC string format.
func hashPassword(ctx context.Context, password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	_, _ = rand.Read(salt) // never fails since Go 1.24

	key, err := deriveKey(ctx, password, salt, argonTime, argonMemory, argonThreads)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// verifyPassword checks a password against a hash from hashPassword.
func verifyPassword(ctx context.Context, password, hash string) (bool, error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return false, errors.New("unknown password hash format")
	}

	var (
		memory, passes uint32
		threads        uint8
	)

	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &passes, &threads); err != nil {
		return false, fmt.Errorf("password hash parameters: %w", err)
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("password hash salt: %w", err)
	}

	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) != argonKeyLen {
		return false, errors.New("password hash has an invalid key")
	}

	got, err := deriveKey(ctx, password, salt, passes, memory, threads)
	if err != nil {
		return false, err
	}

	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
