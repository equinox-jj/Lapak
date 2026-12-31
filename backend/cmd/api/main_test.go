//go:build integration

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
)

// Needs DATABASE_URL (migrated) and REDIS_URL; see `make test-integration`.
// TestMain keeps the accounts of a local .env out of the tests, which make their own.
// It turns the rate limits off, because some tests order more often than a person may.
func TestMain(m *testing.M) {
	_ = os.Setenv("WEB_URL", "http://web.test")
	_ = os.Setenv("PAYMENT_SECRET", paymentSecret)
	_ = os.Setenv("PAYMENT_URL", "http://127.0.0.1:1") // nothing answers
	_ = os.Setenv("RATE_LIMITS", "off")
	_ = os.Unsetenv("MIDTRANS_SERVER_KEY")
	_ = os.Unsetenv("GOOGLE_CLIENT_ID")
	_ = os.Unsetenv("ADMIN_EMAIL")
	_ = os.Unsetenv("DEMO_SELLER_EMAIL")
	os.Exit(m.Run())
}

const paymentSecret = "payment-secret-for-the-integration-tests"

func TestAPISmoke(t *testing.T) {
	check := startAPI(t)
	check("/healthz", 200, `{"data":{"status":"ok"}}`)
	check("/readyz", 200, `{"data":{"status":"ok"}}`)
	check("/nope", 404, `"code":"ROUTE_NOT_FOUND"`)
}

func TestAPIStartsWithoutRedisButIsNotReady(t *testing.T) {
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1/0")
	check := startAPI(t)
	check("/healthz", 200, `"ok"`)
	check("/readyz", 503, `"code":"SERVICE_UNAVAILABLE"`)
}

// newAPI starts the whole app and fills targets, such as a **gin.Engine.
func newAPI(t *testing.T, targets ...any) {
	t.Helper()
	t.Setenv("HTTP_ADDR", "127.0.0.1:0")
	app := fxtest.New(t, options(), fx.Populate(targets...))
	app.RequireStart()
	t.Cleanup(func() { app.RequireStop() })
}

func startAPI(t *testing.T) func(path string, status int, body string) {
	t.Helper()
	var engine *gin.Engine
	newAPI(t, &engine)

	return func(path string, status int, body string) {
		t.Helper()
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != status || !strings.Contains(w.Body.String(), body) {
			t.Errorf("%s: got %d %s", path, w.Code, w.Body)
		}
	}
}
