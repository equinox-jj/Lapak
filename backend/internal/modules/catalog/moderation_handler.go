package catalog

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

func (h *Handler) ListAdminProducts(c *gin.Context, params openapi.ListAdminProductsParams) {
	var v validate.Fields
	filter, limit := productQuery(&v, params.Status, params.Limit, params.Cursor)

	products, more, err := h.service.AllProducts(c.Request.Context(), &v, params.Q, filter, limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.AdminProduct, len(products))
	for i, p := range products {
		data[i] = openapi.AdminProduct{Product: h.productBody(p.Product), Store: storeRefBody(p.Store)}
	}

	page := httpx.Pagination{Limit: limit, HasMore: more}
	if more {
		page.NextCursor = data[len(data)-1].Product.Id
	}

	httpx.List(c.Writer, data, page)
}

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
