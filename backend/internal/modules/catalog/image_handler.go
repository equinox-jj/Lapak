package catalog

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
)

func (h *Handler) CreateUpload(c *gin.Context, store string) {
	storeID, err := parseID(store, ErrProductNotFound)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	var req openapi.CreateUploadRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	upload, err := h.service.CreateUpload(c.Request.Context(), storeID, req.ContentType, req.Size)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.UploadResponse{Data: openapi.Upload{
		Key:       upload.Key,
		UploadUrl: upload.URL,
		Headers:   upload.Headers,
		ExpiresAt: upload.ExpiresAt.UTC(),
	}})
}

func (h *Handler) SetProductImages(c *gin.Context, store, product string) {
	storeID, id, err := parseIDs(store, product, ErrProductNotFound)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	var req openapi.SetProductImagesRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	p, err := h.service.SetProductImages(c.Request.Context(), storeID, id, req.Keys)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.StoreProductResponse{Data: h.productBody(p)})
}
