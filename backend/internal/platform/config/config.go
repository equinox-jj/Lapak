// Package config reads settings from the environment once, at startup.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"go.uber.org/fx"
)

var Module = fx.Module("config", fx.Provide(Load))

type Config struct {
	DatabaseURL string

	// DBMaxConns times the number of processes must stay below the server's limit.
	DBMaxConns int32
	RedisURL   string
	HTTPAddr   string

	// RateLimitsOff counts requests but refuses none, for the load test. The limits
	// on signing in stay.
	RateLimitsOff bool

	// JWTSecret signs access tokens. Only the API needs it, so auth checks it.
	JWTSecret string

	// GoogleClientID is who Google ID tokens must be for. Empty turns off signing in
	// with Google. Tests use their own keys instead of Google's.
	GoogleClientID string
	GoogleKeysURL  string

	// Only the worker sends email, so mailer reports these when they are missing.
	SMTPURL  string // smtp://user:password@host:port
	MailFrom string

	// Only the worker sends push. The key file of the service account is in base64,
	// and empty turns push off. Tests use another URL.
	FirebaseServiceAccount string
	FirebaseURL            string

	// Only the API uses storage, so storage reports these when they are missing.
	// Clients upload to and read from the public URL, the API uses the other.
	StorageURL       string
	StoragePublicURL string
	StorageBucket    string
	StorageRegion    string
	StorageAccessKey string
	StorageSecretKey string

	// Only payment uses these, so it reports them when they are missing. The
	// secret signs requests to the provider and its webhooks.
	PaymentURL    string
	PaymentSecret string

	// With a server key, Midtrans takes the payments instead. It signs its webhooks
	// with the other key. The URLs are those of its sandbox unless they are set.
	MidtransServerKey    string
	MidtransSignatureKey string
	MidtransSnapURL      string
	MidtransAPIURL       string

	// WebURL starts the links in emails and the page to return to after paying.
	WebURL string

	// The first admin, created when there is none. Empty skips it.
	AdminEmail    string
	AdminPassword string

	// The owner of an approved demo store, created when missing. Empty skips it.
	DemoSellerEmail    string
	DemoSellerPassword string
}

func Load() (Config, error) {
	c := Config{
		DatabaseURL:    os.Getenv("DATABASE_URL"),
		RedisURL:       os.Getenv("REDIS_URL"),
		HTTPAddr:       or(os.Getenv("HTTP_ADDR"), ":8080"),
		JWTSecret:      os.Getenv("JWT_SECRET"),
		GoogleClientID: os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleKeysURL:  or(os.Getenv("GOOGLE_KEYS_URL"), "https://www.googleapis.com/oauth2/v3/certs"),

		SMTPURL:       os.Getenv("SMTP_URL"),
		MailFrom:      os.Getenv("MAIL_FROM"),
		WebURL:        os.Getenv("WEB_URL"),
		AdminEmail:    os.Getenv("ADMIN_EMAIL"),
		AdminPassword: os.Getenv("ADMIN_PASSWORD"),

		FirebaseServiceAccount: os.Getenv("FIREBASE_SERVICE_ACCOUNT"),
		FirebaseURL:            or(os.Getenv("FIREBASE_URL"), "https://fcm.googleapis.com"),

		StorageURL:       os.Getenv("STORAGE_URL"),
		StoragePublicURL: os.Getenv("STORAGE_PUBLIC_URL"),
		StorageBucket:    os.Getenv("STORAGE_BUCKET"),
		StorageRegion:    or(os.Getenv("STORAGE_REGION"), "us-east-1"),
		StorageAccessKey: os.Getenv("STORAGE_ACCESS_KEY"),
		StorageSecretKey: os.Getenv("STORAGE_SECRET_KEY"),

		PaymentURL:    os.Getenv("PAYMENT_URL"),
		PaymentSecret: os.Getenv("PAYMENT_SECRET"),

		MidtransServerKey:    os.Getenv("MIDTRANS_SERVER_KEY"),
		MidtransSignatureKey: os.Getenv("MIDTRANS_SIGNATURE_KEY"),
		MidtransSnapURL:      or(os.Getenv("MIDTRANS_SNAP_URL"), "https://app.sandbox.midtrans.com"),
		MidtransAPIURL:       or(os.Getenv("MIDTRANS_API_URL"), "https://api.sandbox.midtrans.com"),

		DemoSellerEmail:    os.Getenv("DEMO_SELLER_EMAIL"),
		DemoSellerPassword: os.Getenv("DEMO_SELLER_PASSWORD"),
	}

	var errs []error
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if c.RedisURL == "" {
		errs = append(errs, errors.New("REDIS_URL is required"))
	}

	switch v := os.Getenv("RATE_LIMITS"); v {
	case "", "on":
	case "off":
		c.RateLimitsOff = true
	default:
		errs = append(errs, fmt.Errorf("RATE_LIMITS must be on or off, got %q", v))
	}

	switch v := os.Getenv("APP_ENV"); v {
	case "", "development":
	case "production":
		errs = append(errs, c.checkProduction()...)
	default:
		errs = append(errs, fmt.Errorf("APP_ENV must be development or production, got %q", v))
	}

	n, err := strconv.ParseInt(or(os.Getenv("DB_MAX_CONNS"), "10"), 10, 32)
	if err != nil || n < 1 {
		errs = append(errs, fmt.Errorf("DB_MAX_CONNS must be a positive number, got %q", os.Getenv("DB_MAX_CONNS")))
	}

	c.DBMaxConns = int32(n)
	return c, errors.Join(errs...)
}

// exampleSecrets are in .env.example, which everyone can read.
var exampleSecrets = []struct{ name, value string }{
	{"DATABASE_URL", ":lapak-local@"},
	{"JWT_SECRET", "local-development-only"},
	{"PAYMENT_SECRET", "local-development-only"},
	{"STORAGE_SECRET_KEY", "lapak-local"},
	{"ADMIN_PASSWORD", "local-admin-password"},
	{"DEMO_SELLER_PASSWORD", "local-seller-password"},
}

// checkProduction finds settings that are only safe on a developer's machine.
func (c Config) checkProduction() []error {
	var errs []error
	if c.MidtransServerKey == "" {
		errs = append(errs, errors.New(
			"MIDTRANS_SERVER_KEY is required in production, because anyone can pay in the simulator"))
	}

	if c.RateLimitsOff {
		errs = append(errs, errors.New("RATE_LIMITS cannot be off in production"))
	}

	for _, secret := range exampleSecrets {
		if strings.Contains(os.Getenv(secret.name), secret.value) {
			errs = append(errs, fmt.Errorf("%s must not be the value of .env.example in production", secret.name))
		}
	}

	return errs
}

func or(v, fallback string) string {
	if v == "" {
		return fallback
	}

	return v
}
