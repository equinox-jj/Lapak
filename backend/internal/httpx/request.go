package httpx

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

const maxBody = 1 << 20 // 1 MiB

// Decode reads a JSON body into v. The error is safe to pass to Fail.
func Decode(c *gin.Context, v any) error {
	body := http.MaxBytesReader(c.Writer, c.Request.Body, maxBody)
	if err := json.NewDecoder(body).Decode(v); err != nil {
		return apperr.New("BAD_REQUEST", "The request body is not valid JSON for this endpoint.")
	}

	return nil
}
