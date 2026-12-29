package store

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler { return &Handler{service: service} }

func (h *Handler) CreateStore(c *gin.Context) {
	var req openapi.CreateStoreRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	var description string
	if req.Description != nil {
		description = *req.Description
	}

	s, err := h.service.Create(c.Request.Context(), httpx.CurrentIdentity(c).UserID, req.Name, description)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Header("Location", "/v1/stores/"+s.ID.String())
	httpx.JSON(c.Writer, http.StatusCreated, openapi.StoreResponse{Data: storeBody(s)})
}

func (h *Handler) ListMyStores(c *gin.Context) {
	stores, err := h.service.ListMine(c.Request.Context(), httpx.CurrentIdentity(c).UserID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.Store, len(stores))
	for i, s := range stores {
		data[i] = storeBody(s)
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.StoresResponse{Data: data})
}

func (h *Handler) UpdateStore(c *gin.Context, storeID string) {
	id, err := uuid.Parse(storeID)
	if err != nil {
		httpx.Fail(c, ErrStoreNotFound)
		return
	}

	var req openapi.UpdateStoreRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	s, err := h.service.Update(c.Request.Context(), httpx.CurrentIdentity(c).UserID, id, Changes{
		Name:        req.Name,
		Description: req.Description,
		LogoURL:     req.LogoUrl,
	})
	writeStore(c, s, err)
}

func (h *Handler) ResubmitStore(c *gin.Context, storeID string) {
	id, err := uuid.Parse(storeID)
	if err != nil {
		httpx.Fail(c, ErrStoreNotFound)
		return
	}

	s, err := h.service.Resubmit(c.Request.Context(), httpx.CurrentIdentity(c).UserID, id)
	writeStore(c, s, err)
}

func writeStore(c *gin.Context, s Store, err error) {
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.StoreResponse{Data: storeBody(s)})
}

func storeBody(s Store) openapi.Store {
	body := openapi.Store{
		Id:     s.ID.String(),
		Name:   s.Name,
		Slug:   s.Slug,
		Status: openapi.StoreStatus(s.Status),
	}

	if s.Description != "" {
		body.Description = &s.Description
	}

	if s.LogoURL != "" {
		body.LogoUrl = &s.LogoURL
	}

	return body
}
