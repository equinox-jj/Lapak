package inventory

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

type Handler struct{ service *Service }

func NewHandler(service *Service) *Handler { return &Handler{service: service} }

func (h *Handler) ListStock(c *gin.Context, store string, params openapi.ListStockParams) {
	storeID, err := uuid.Parse(store)
	if err != nil {
		httpx.Fail(c, ErrVariantNotFound)
		return
	}

	var v validate.Fields
	filter := Filter{OnlyLow: params.LowStock != nil && *params.LowStock}
	limit := v.PageLimit(params.Limit)
	if params.Cursor != nil {
		id, err := uuid.Parse(*params.Cursor)
		if err != nil {
			v.Add(apperr.Field{Name: "cursor", Code: "INVALID_FORMAT", Message: "Must be a nextCursor of this list."})
		}

		filter.AfterID = &id
	}

	if err := v.Err(); err != nil {
		httpx.Fail(c, err)
		return
	}

	list, more, err := h.service.List(c.Request.Context(), storeID, filter, limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.StockItem, len(list))
	for i, s := range list {
		data[i] = stockBody(s)
	}

	page := httpx.Pagination{Limit: limit, HasMore: more}
	if more {
		page.NextCursor = data[len(data)-1].VariantId
	}

	httpx.List(c.Writer, data, page)
}

func (h *Handler) AdjustStock(c *gin.Context, store, variant string) {
	storeID, storeErr := uuid.Parse(store)
	variantID, variantErr := uuid.Parse(variant)
	if storeErr != nil || variantErr != nil {
		httpx.Fail(c, ErrVariantNotFound)
		return
	}

	var req openapi.AdjustStockRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	s, err := h.service.Adjust(c.Request.Context(), storeID, variantID, req.Delta, string(req.Reason))
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.StockItemResponse{Data: stockBody(s)})
}

func stockBody(s Stock) openapi.StockItem {
	return openapi.StockItem{
		VariantId:         s.VariantID.String(),
		Sku:               s.SKU,
		Attributes:        s.Attributes,
		IsActive:          s.IsActive,
		ProductId:         s.ProductID.String(),
		ProductName:       s.ProductName,
		OnHand:            s.OnHand,
		Reserved:          s.Reserved,
		Available:         s.Available(),
		LowStockThreshold: s.LowStockThreshold,
	}
}
