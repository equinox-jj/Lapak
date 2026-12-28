package httpx

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"runtime/debug"
	"time"

	"github.com/gin-gonic/gin"
)

const traceKey = "traceId"

// traceparent is the W3C header: version-traceid-parentid-flags.
var traceparent = regexp.MustCompile(`^[0-9a-f]{2}-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}$`)

// TraceID returns the ID set by TraceAndLog.
func TraceID(c *gin.Context) string { return c.GetString(traceKey) }

// Recover turns a panic into INTERNAL_ERROR.
func Recover() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			r := recover()
			if r == nil {
				return
			}

			// The server's own signal to drop the connection.
			if e, ok := r.(error); ok && errors.Is(e, http.ErrAbortHandler) {
				panic(r)
			}

			err := fmt.Errorf("panic: %v\n%s", r, debug.Stack())
			if c.Writer.Written() { // too late to send a problem
				slog.ErrorContext(c.Request.Context(), "panic after response started",
					"error", err, "traceId", TraceID(c))
				c.Abort()
				return
			}

			Fail(c, err)
		}()

		c.Next()
	}
}

// TraceAndLog continues the caller's trace or starts one, then logs the
// request. It logs the route pattern, not the URL, to keep tokens and personal
// data out of logs.
func TraceAndLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Set(traceKey, traceID(c.GetHeader("traceparent")))
		c.Next()

		slog.InfoContext(c.Request.Context(), "request",
			"traceId", TraceID(c), "method", c.Request.Method, "route", c.FullPath(),
			"status", c.Writer.Status(), "durationMs", time.Since(start).Milliseconds())
	}
}

func traceID(header string) string {
	if m := traceparent.FindStringSubmatch(header); m != nil {
		return m[1]
	}

	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails since Go 1.24
	return hex.EncodeToString(b[:])
}
