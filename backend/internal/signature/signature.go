// Package signature proves that an HTTP body comes from someone who knows a
// shared secret.
package signature

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// Header is where the signature goes.
const Header = "X-Signature"

// maxAge limits how long a captured request can be sent again.
const maxAge = 5 * time.Minute

// Sign returns a value for Header.
func Sign(secret string, body []byte, now time.Time) string {
	timestamp := strconv.FormatInt(now.Unix(), 10)
	return "t=" + timestamp + ",v1=" + hex.EncodeToString(mac(secret, timestamp, body))
}

// Valid reports whether the value was made for this body in the last minutes.
func Valid(secret, value string, body []byte, now time.Time) bool {
	timestamp, sum, ok := strings.Cut(strings.TrimPrefix(value, "t="), ",v1=")
	if !ok {
		return false
	}

	got, err := hex.DecodeString(sum)
	if err != nil || !hmac.Equal(got, mac(secret, timestamp, body)) {
		return false
	}

	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	return err == nil && now.Sub(time.Unix(seconds, 0)).Abs() <= maxAge
}

func mac(secret, timestamp string, body []byte) []byte {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(timestamp + "."))
	h.Write(body)
	return h.Sum(nil)
}
