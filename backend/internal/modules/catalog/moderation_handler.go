package catalog

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
)

func (h *Handler) BlockProduct(c *gin.Context, product string) {
	id, err := parseID(product, ErrProductNotFound)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	var req openapi.BlockProductRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	actorID := httpx.CurrentIdentity(c).UserID
	if err := h.service.BlockProduct(c.Request.Context(), actorID, id, req.Reason); err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func (h *Handler) UnblockProduct(c *gin.Context, product string) {
	id, err := parseID(product, ErrProductNotFound)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	if err := h.service.UnblockProduct(c.Request.Context(), httpx.CurrentIdentity(c).UserID, id); err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}
