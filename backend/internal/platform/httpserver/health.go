package httpserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
)

// Health serves the probes.
type Health struct {
	queries *db.Queries
	redis   *redis.Client
}

func NewHealth(pool *pgxpool.Pool, rdb *redis.Client) *Health {
	return &Health{queries: db.New(pool), redis: rdb}
}

func (h *Health) GetHealth(c *gin.Context) { ok(c) }

func (h *Health) GetReadiness(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()

	migrated, dbErr := h.queries.IsSchemaReady(ctx)
	if dbErr == nil && !migrated {
		dbErr = errors.New("system roles are missing")
	}

	if err := errors.Join(dbErr, h.redis.Ping(ctx).Err()); err != nil {
		slog.WarnContext(ctx, "not ready", "error", err, "traceId", httpx.TraceID(c))
		httpx.Fail(c, apperr.New("SERVICE_UNAVAILABLE", "A dependency is not ready."))
		return
	}

	ok(c)
}

func ok(c *gin.Context) {
	httpx.JSON(c.Writer, http.StatusOK, openapi.HealthResponse{Data: openapi.Health{Status: "ok"}})
}
