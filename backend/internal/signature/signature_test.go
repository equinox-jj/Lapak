package signature

import (
	"strings"
	"testing"
	"time"
)

func TestValid(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	good := Sign("secret", []byte("body"), now)

	for name, tt := range map[string]struct {
		secret, value, body string
		at                  time.Time
		want                bool
	}{
		"good":            {"secret", good, "body", now, true},
		"4 minutes later": {"secret", good, "body", now.Add(4 * time.Minute), true},
		"6 minutes later": {"secret", good, "body", now.Add(6 * time.Minute), false},
		"from the future": {"secret", good, "body", now.Add(-6 * time.Minute), false},
		"other secret":    {"secret2", good, "body", now, false},
		"other body":      {"secret", good, "body2", now, false},
		"other time":      {"secret", strings.Replace(good, "t=18", "t=19", 1), "body", now, false},
		"empty":           {"secret", "", "body", now, false},
		"no signature":    {"secret", "t=1800000000,v1=", "body", now, false},
		"not hex":         {"secret", "t=1800000000,v1=zz", "body", now, false},
	} {
		if got := Valid(tt.secret, tt.value, []byte(tt.body), tt.at); got != tt.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}
