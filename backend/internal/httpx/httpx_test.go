package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

func serve(t *testing.T, h gin.HandlerFunc, traceparent string) (*httptest.ResponseRecorder, Problem) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Recover(), TraceAndLog())
	r.GET("/x", h)

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("traceparent", traceparent)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	var p Problem
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatalf("body %q: %v", w.Body, err)
	}

	return w, p
}

func TestFail(t *testing.T) {
	tests := map[string]struct {
		err    error
		status int
		code   string
	}{
		"known code":     {apperr.New("INSUFFICIENT_STOCK", "Not enough stock."), 409, "INSUFFICIENT_STOCK"},
		"wrapped":        {fmt.Errorf("reserve: %w", apperr.New("FORBIDDEN", "")), 403, "FORBIDDEN"},
		"named resource": {apperr.New("ORDER_NOT_FOUND", ""), 404, "ORDER_NOT_FOUND"},
		"unmapped code":  {apperr.New("SURPRISE", "secret"), 500, "INTERNAL_ERROR"},
		"unknown error":  {errors.New("pq: password secret"), 500, "INTERNAL_ERROR"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			w, p := serve(t, func(c *gin.Context) { Fail(c, tt.err) }, "")
			if w.Code != tt.status || p.Status != tt.status || p.Code != tt.code {
				t.Errorf("got %d %+v", w.Code, p)
			}
			if ct := w.Header().Get("Content-Type"); ct != "application/problem+json" {
				t.Errorf("content type %q", ct)
			}
			if strings.Contains(w.Body.String(), "secret") {
				t.Errorf("internal detail leaked: %s", w.Body)
			}
			if len(p.TraceID) != 32 {
				t.Errorf("trace ID %q", p.TraceID)
			}
		})
	}
}

func TestFailListsEveryField(t *testing.T) {
	_, p := serve(t, func(c *gin.Context) {
		Fail(c, apperr.Validation(
			apperr.Field{Name: "email", Code: "INVALID_FORMAT", Message: "Must be a valid email address."},
			apperr.Field{Name: "password", Code: "TOO_SHORT", Message: "Use at least 10 characters."},
		))
	}, "")
	if p.Status != 422 || len(p.Errors) != 2 || p.Errors[1].Field != "password" {
		t.Errorf("got %+v", p)
	}
}

func TestPanicBecomesProblemWithCallersTrace(t *testing.T) {
	const trace = "4bf92f3577b34da6a3ce929d0e0e4736"
	w, p := serve(t, func(*gin.Context) { panic("secret") }, "00-"+trace+"-00f067aa0ba902b7-01")
	if w.Code != 500 || p.Code != "INTERNAL_ERROR" || p.TraceID != trace ||
		strings.Contains(w.Body.String(), "secret") {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}
