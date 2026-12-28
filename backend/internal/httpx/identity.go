package httpx

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const identityKey = "identity"

// Identity is the signed-in user behind a request.
type Identity struct {
	UserID    uuid.UUID
	SessionID uuid.UUID
}

func SetIdentity(c *gin.Context, id Identity) { c.Set(identityKey, id) }

// CurrentIdentity panics on a public route, which has no identity. Using it
// there is a mistake, and must not pass as an empty user.
func CurrentIdentity(c *gin.Context) Identity { return c.MustGet(identityKey).(Identity) }
