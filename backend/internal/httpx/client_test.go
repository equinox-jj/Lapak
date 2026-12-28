package httpx

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestClientNetwork(t *testing.T) {
	for remote, want := range map[string]string{
		"203.0.113.7:1234":          "203.0.113.7",
		"[::ffff:203.0.113.7]:1234": "203.0.113.7",
		"[2001:db8:1:2:3::4]:1234":  "2001:db8:1:2::/64",
	} {
		gin.SetMode(gin.TestMode)
		c, r := gin.CreateTestContext(httptest.NewRecorder())
		if err := r.SetTrustedProxies(nil); err != nil {
			t.Fatal(err)
		}

		c.Request = httptest.NewRequest("GET", "/", nil)
		c.Request.RemoteAddr = remote
		c.Request.Header.Set("X-Forwarded-For", "198.51.100.1") // not trusted

		if got := ClientNetwork(c); got != want {
			t.Errorf("%s: got %q, want %q", remote, got, want)
		}
	}
}
