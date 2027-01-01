package config

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// loadExample puts .env.example in the environment.
func loadExample(t *testing.T) {
	t.Helper()
	f, err := os.Open("../../../../.env.example")
	if err != nil {
		t.Fatal(err)
	}

	defer f.Close()

	lines := bufio.NewScanner(f)
	for lines.Scan() {
		if name, value, ok := strings.Cut(lines.Text(), "="); ok && !strings.HasPrefix(name, "#") {
			t.Setenv(name, value)
		}
	}

	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestExampleIsOnlyForDevelopment(t *testing.T) {
	loadExample(t)
	t.Setenv("RATE_LIMITS", "off")
	t.Setenv("APP_ENV", "")
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("APP_ENV", "production")
	_, err := Load()
	if err == nil {
		t.Fatal("production started with the example settings")
	}

	for _, name := range []string{
		"DATABASE_URL", "JWT_SECRET", "PAYMENT_SECRET", "STORAGE_SECRET_KEY",
		"ADMIN_PASSWORD", "DEMO_SELLER_PASSWORD", "MIDTRANS_SERVER_KEY", "RATE_LIMITS",
	} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("%s is not refused: %v", name, err)
		}
	}

	if strings.Contains(err.Error(), "lapak-local") {
		t.Errorf("the error shows a secret: %v", err)
	}
}

func TestProductionStartsWithItsOwnSecrets(t *testing.T) {
	loadExample(t)
	for name, value := range map[string]string{
		"APP_ENV":              "production",
		"RATE_LIMITS":          "on",
		"DATABASE_URL":         "postgres://lapak:own@db:5432/lapak",
		"JWT_SECRET":           "a-secret-that-only-this-server-has",
		"PAYMENT_SECRET":       "",
		"STORAGE_SECRET_KEY":   "own",
		"ADMIN_PASSWORD":       "own",
		"DEMO_SELLER_PASSWORD": "",
		"MIDTRANS_SERVER_KEY":  "key",
	} {
		t.Setenv(name, value)
	}

	if _, err := Load(); err != nil {
		t.Error(err)
	}
}

func TestUnknownEnvironment(t *testing.T) {
	loadExample(t)
	t.Setenv("APP_ENV", "prod")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "APP_ENV") {
		t.Errorf("got %v", err)
	}
}
