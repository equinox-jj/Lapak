// Command api serves the REST API.
package main

import (
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/modules/auth"
	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/httpserver"
	"github.com/equinox-jj/Lapak/backend/internal/platform/observability"
	"github.com/equinox-jj/Lapak/backend/internal/platform/postgres"
	"github.com/equinox-jj/Lapak/backend/internal/platform/redis"
)

// server is every endpoint in the contract. Embed each module's *Handler here;
// the build fails while an operation in openapi.yaml has no implementation.
type server struct {
	fx.In
	*httpserver.Health
	*auth.Handler
}

func options() fx.Option {
	return fx.Options(
		fx.StopTimeout(30*time.Second),
		observability.Module,
		config.Module,
		postgres.Module,
		redis.Module,
		httpserver.Module,
		auth.Module,
		fx.Invoke(func(r *gin.Engine, s server) { openapi.RegisterHandlers(r, s) }),
	)
}

func main() { fx.New(options()).Run() }
