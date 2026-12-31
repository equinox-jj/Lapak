package main

import (
	"time"

	"github.com/gin-gonic/gin"

	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/platform/ratelimit"
)

// The limits of section 3 in docs/backend/03-api-spec.md. Auth has its own, which
// also count the email.
var (
	checkoutLimit = ratelimit.Rule{Name: "checkout", Max: 10, Window: time.Minute, FailOpen: true}
	userLimit     = ratelimit.Rule{Name: "user", Max: 120, Window: time.Minute, FailOpen: true}
	publicLimit   = ratelimit.Rule{Name: "public", Max: 60, Window: time.Minute, FailOpen: true}

	// checkoutRoutes order or pay. They share checkoutLimit.
	checkoutRoutes = map[string]bool{
		"POST /v1/checkouts":             true,
		"POST /v1/checkouts/:id/confirm": true,
		"POST /v1/checkouts/:id/pay":     true,
	}

	// unlimitedRoutes are public routes that publicLimit leaves alone.
	unlimitedRoutes = map[string]bool{
		"GET /healthz": true,
		"GET /readyz":  true,

		// Auth limits these itself, except the two that need a secret token.
		"POST /v1/auth/register":        true,
		"POST /v1/auth/verify-email":    true,
		"POST /v1/auth/login":           true,
		"POST /v1/auth/google":          true,
		"POST /v1/auth/refresh":         true,
		"POST /v1/auth/forgot-password": true,
		"POST /v1/auth/reset-password":  true,

		// Every webhook comes from the provider, and none may be lost.
		"POST /v1/webhooks/payments/:provider": true,
	}
)

// limit counts the request for the signed-in user, or else for the network it
// comes from.
func (s server) limit(c *gin.Context, route string) {
	if unlimitedRoutes[route] {
		return
	}

	rule, client := publicLimit, httpx.ClientNetwork(c)
	if identity, ok := httpx.OptionalIdentity(c); ok {
		rule, client = userLimit, identity.UserID.String()
		if checkoutRoutes[route] {
			rule = checkoutLimit
		}
	}

	if err := s.Limiter.Allow(c.Request.Context(), rule, client); err != nil && !s.Config.RateLimitsOff {
		httpx.Fail(c, err)
	}
}
