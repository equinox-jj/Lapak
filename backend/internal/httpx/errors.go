package httpx

import (
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

const problemBase = "https://api.example.com/problems/"

// statusByCode follows section 2 of docs/backend/03-api-spec.md. Codes ending
// in _NOT_FOUND are 404 and need no entry.
var statusByCode = map[string]int{
	"BAD_REQUEST":            http.StatusBadRequest,
	"INVALID_TOKEN":          http.StatusBadRequest,
	"UNAUTHORIZED":           http.StatusUnauthorized,
	"INVALID_CREDENTIALS":    http.StatusUnauthorized,
	"TOKEN_REUSED":           http.StatusUnauthorized,
	"INVALID_SIGNATURE":      http.StatusUnauthorized,
	"FORBIDDEN":              http.StatusForbidden,
	"ACCOUNT_SUSPENDED":      http.StatusForbidden,
	"EMAIL_NOT_VERIFIED":     http.StatusForbidden,
	"STORE_NOT_APPROVED":     http.StatusForbidden,
	"AGENT_FORBIDDEN":        http.StatusForbidden,
	"CONFLICT":               http.StatusConflict,
	"EMAIL_TAKEN":            http.StatusConflict,
	"INSUFFICIENT_STOCK":     http.StatusConflict,
	"ITEM_UNAVAILABLE":       http.StatusConflict,
	"INVALID_TRANSITION":     http.StatusConflict,
	"ROLE_IN_USE":            http.StatusConflict,
	"REQUEST_IN_PROGRESS":    http.StatusConflict,
	"VALIDATION_ERROR":       http.StatusUnprocessableEntity,
	"VOUCHER_INVALID":        http.StatusUnprocessableEntity,
	"IDEMPOTENCY_MISMATCH":   http.StatusUnprocessableEntity,
	"RATE_LIMITED":           http.StatusTooManyRequests,
	"PAYMENT_PROVIDER_ERROR": http.StatusBadGateway,
	"SERVICE_UNAVAILABLE":    http.StatusServiceUnavailable,
}

// Fail is the single place an error becomes a response. Errors that are not an
// *apperr.Error with a known code are logged and hidden behind INTERNAL_ERROR.
func Fail(c *gin.Context, err error) {
	var e *apperr.Error
	if errors.As(err, &e) {
		status, ok := statusByCode[e.Code]
		if !ok && strings.HasSuffix(e.Code, "_NOT_FOUND") {
			status, ok = http.StatusNotFound, true
		}
		if ok {
			writeProblem(c, status, e)
			return
		}
	}

	slog.ErrorContext(c.Request.Context(), "unhandled error",
		"error", err, "traceId", TraceID(c), "route", c.FullPath())
	writeProblem(c, http.StatusInternalServerError, &apperr.Error{Code: "INTERNAL_ERROR"})
}

func writeProblem(c *gin.Context, status int, e *apperr.Error) {
	c.Abort()

	p := Problem{
		Type:     problemBase + strings.ReplaceAll(strings.ToLower(e.Code), "_", "-"),
		Title:    http.StatusText(status),
		Status:   status,
		Detail:   e.Detail,
		Instance: c.Request.URL.Path,
		Code:     e.Code,
		TraceID:  TraceID(c),
	}

	if e.Code == "VALIDATION_ERROR" {
		p.Title = "Validation failed"
	}

	for _, f := range e.Fields {
		p.Errors = append(p.Errors, FieldError{Field: f.Name, Code: f.Code, Message: f.Message})
	}

	if e.RetryAfter > 0 {
		c.Header("Retry-After", strconv.Itoa(int(math.Ceil(e.RetryAfter.Seconds()))))
	}

	Error(c.Writer, p)
}
