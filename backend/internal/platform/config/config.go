// Package config reads settings from the environment once, at startup.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"go.uber.org/fx"
)

var Module = fx.Module("config", fx.Provide(Load))

type Config struct {
	DatabaseURL string

	// DBMaxConns times the number of processes must stay below the server's limit.
	DBMaxConns int32
	RedisURL   string
	HTTPAddr   string

	// JWTSecret signs access tokens. Only the API needs it, so auth checks it.
	JWTSecret string

	// Only the worker sends email, so mailer reports these when they are missing.
	SMTPURL  string // smtp://user:password@host:port
	MailFrom string

	// WebURL starts the links in emails.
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
		DatabaseURL:   os.Getenv("DATABASE_URL"),
		RedisURL:      os.Getenv("REDIS_URL"),
		HTTPAddr:      or(os.Getenv("HTTP_ADDR"), ":8080"),
		JWTSecret:     os.Getenv("JWT_SECRET"),
		SMTPURL:       os.Getenv("SMTP_URL"),
		MailFrom:      os.Getenv("MAIL_FROM"),
		WebURL:        os.Getenv("WEB_URL"),
		AdminEmail:    os.Getenv("ADMIN_EMAIL"),
		AdminPassword: os.Getenv("ADMIN_PASSWORD"),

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

	n, err := strconv.ParseInt(or(os.Getenv("DB_MAX_CONNS"), "10"), 10, 32)
	if err != nil || n < 1 {
		errs = append(errs, fmt.Errorf("DB_MAX_CONNS must be a positive number, got %q", os.Getenv("DB_MAX_CONNS")))
	}

	c.DBMaxConns = int32(n)
	return c, errors.Join(errs...)
}

func or(v, fallback string) string {
	if v == "" {
		return fallback
	}

	return v
}
