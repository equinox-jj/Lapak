// Command api serves the REST API.
package main

import (
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/modules/auth"
	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/httpserver"
	"github.com/equinox-jj/Lapak/backend/internal/platform/observability"
	"github.com/equinox-jj/Lapak/backend/internal/platform/postgres"
	"github.com/equinox-jj/Lapak/backend/internal/platform/ratelimit"
	"github.com/equinox-jj/Lapak/backend/internal/platform/redis"
)

// server is every endpoint in the contract. Embed each module's *Handler here;
// the build fails while an operation in openapi.yaml has no implementation.
type server struct {
	fx.In
	*httpserver.Health
	*auth.Handler
}

// publicRoutes work without an access token; every other route needs one. Keep
// it in step with `security: []` in openapi.yaml, which the generator ignores.
var publicRoutes = map[string]bool{
	"GET /healthz":                  true,
	"GET /readyz":                   true,
	"POST /v1/auth/register":        true,
	"POST /v1/auth/verify-email":    true,
	"POST /v1/auth/login":           true,
	"POST /v1/auth/refresh":         true,
	"POST /v1/auth/forgot-password": true,
	"POST /v1/auth/reset-password":  true,
}

func (s server) authenticate(c *gin.Context) {
	if !publicRoutes[c.Request.Method+" "+c.FullPath()] {
		s.Authenticate(c)
	}
}

func options() fx.Option {
	return fx.Options(
		fx.StopTimeout(30*time.Second),
		observability.Module,
		config.Module,
		postgres.Module,
		redis.Module,
		ratelimit.Module,
		httpserver.Module,
		auth.Module,
		fx.Invoke(func(r *gin.Engine, s server) {
			openapi.RegisterHandlersWithOptions(r, s, openapi.GinServerOptions{
				Middlewares: []openapi.MiddlewareFunc{s.authenticate},

				// Called when a path or query parameter has the wrong type.
				ErrorHandler: func(c *gin.Context, err error, _ int) {
					httpx.Fail(c, apperr.New("BAD_REQUEST", err.Error()))
				},
			})
		}),
	)
}

func main() { fx.New(options()).Run() }
