package httpx

import (
	"net/netip"

	"github.com/gin-gonic/gin"
)

// ClientNetwork identifies the caller for rate limits. For IPv6 it is the /64
// network, because one customer usually has all of its addresses.
func ClientNetwork(c *gin.Context) string {
	addr, err := netip.ParseAddr(c.ClientIP())
	if err != nil {
		return ""
	}

	if addr = addr.Unmap(); addr.Is6() {
		if network, err := addr.WithZone("").Prefix(64); err == nil {
			return network.String()
		}
	}

	return addr.String()
}
