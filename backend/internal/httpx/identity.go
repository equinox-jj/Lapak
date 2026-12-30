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

// OptionalIdentity is for routes that guests can use too. It reports false for a
// guest.
func OptionalIdentity(c *gin.Context) (Identity, bool) {
	id, ok := c.Get(identityKey)
	if !ok {
		return Identity{}, false
	}

	return id.(Identity), true
}
