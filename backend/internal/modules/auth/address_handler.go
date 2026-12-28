package auth

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
)

func (h *Handler) ListAddresses(c *gin.Context) {
	addresses, err := h.service.Addresses(c.Request.Context(), httpx.CurrentIdentity(c).UserID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.Address, len(addresses))
	for i, a := range addresses {
		data[i] = addressBody(a)
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.AddressesResponse{Data: data})
}

func (h *Handler) CreateAddress(c *gin.Context) {
	var req openapi.CreateAddressRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	a, err := h.service.CreateAddress(c.Request.Context(), httpx.CurrentIdentity(c).UserID, AddressChanges{
		Label:         req.Label,
		RecipientName: &req.RecipientName,
		Phone:         &req.Phone,
		Line1:         &req.Line1,
		City:          &req.City,
		Province:      &req.Province,
		PostalCode:    &req.PostalCode,
		IsDefault:     req.IsDefault,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Header("Location", "/v1/me/addresses/"+a.ID.String())
	httpx.JSON(c.Writer, http.StatusCreated, openapi.AddressResponse{Data: addressBody(a)})
}

func (h *Handler) UpdateAddress(c *gin.Context, id string) {
	addressID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrAddressNotFound)
		return
	}

	var req openapi.UpdateAddressRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	a, err := h.service.UpdateAddress(c.Request.Context(), httpx.CurrentIdentity(c).UserID, addressID, AddressChanges{
		Label:         req.Label,
		RecipientName: req.RecipientName,
		Phone:         req.Phone,
		Line1:         req.Line1,
		City:          req.City,
		Province:      req.Province,
		PostalCode:    req.PostalCode,
		IsDefault:     req.IsDefault,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.AddressResponse{Data: addressBody(a)})
}

func (h *Handler) DeleteAddress(c *gin.Context, id string) {
	addressID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrAddressNotFound)
		return
	}

	if err := h.service.DeleteAddress(c.Request.Context(), httpx.CurrentIdentity(c).UserID, addressID); err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func addressBody(a Address) openapi.Address {
	return openapi.Address{
		Id:            a.ID.String(),
		Label:         optional(a.Label),
		RecipientName: a.RecipientName,
		Phone:         a.Phone,
		Line1:         a.Line1,
		City:          a.City,
		Province:      a.Province,
		PostalCode:    a.PostalCode,
		IsDefault:     a.IsDefault,
	}
}
