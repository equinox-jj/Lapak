package cart

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/money"
	"github.com/equinox-jj/Lapak/backend/internal/platform/storage"
)

type Handler struct {
	service *Service
	files   *storage.Storage
}

func NewHandler(service *Service, files *storage.Storage) *Handler {
	return &Handler{service: service, files: files}
}

func (h *Handler) GetCart(c *gin.Context, params openapi.GetCartParams) {
	owner, err := currentOwner(c, params.XGuestToken)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	cart, err := h.service.Cart(c.Request.Context(), owner)
	h.write(c, cart, err)
}

func (h *Handler) SetCartItem(c *gin.Context, variant string, params openapi.SetCartItemParams) {
	owner, err := currentOwner(c, params.XGuestToken)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	variantID, err := uuid.Parse(variant)
	if err != nil {
		httpx.Fail(c, ErrVariantNotFound)
		return
	}

	var req openapi.SetCartItemRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	cart, err := h.service.SetItem(c.Request.Context(), owner, variantID, req.Quantity)
	h.write(c, cart, err)
}

func (h *Handler) RemoveCartItem(c *gin.Context, variant string, params openapi.RemoveCartItemParams) {
	owner, err := currentOwner(c, params.XGuestToken)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	variantID, err := uuid.Parse(variant)
	if err != nil {
		httpx.Fail(c, ErrVariantNotFound)
		return
	}

	cart, err := h.service.RemoveItem(c.Request.Context(), owner, variantID)
	h.write(c, cart, err)
}

func (h *Handler) MergeCart(c *gin.Context) {
	var req openapi.MergeCartRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	guest, ok := Guest(req.GuestToken)
	if !ok {
		httpx.Fail(c, badGuestToken("guestToken"))
		return
	}

	cart, err := h.service.Merge(c.Request.Context(), httpx.CurrentIdentity(c).UserID, guest)
	h.write(c, cart, err)
}

// currentOwner is the signed-in user, or else the guest with this token.
func currentOwner(c *gin.Context, token *string) (Owner, error) {
	if identity, ok := httpx.OptionalIdentity(c); ok {
		return User(identity.UserID), nil
	}

	if token != nil {
		if guest, ok := Guest(*token); ok {
			return guest, nil
		}
	}

	return Owner{}, badGuestToken("X-Guest-Token")
}

func badGuestToken(field string) error {
	return apperr.Validation(apperr.Field{
		Name:    field,
		Code:    "INVALID_FORMAT",
		Message: "Must be 32 to 128 letters, digits, - or _. Not needed when signed in.",
	})
}

func (h *Handler) write(c *gin.Context, cart Cart, err error) {
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	body := openapi.Cart{Stores: make([]openapi.CartStore, len(cart.Stores))}
	var subtotal int64
	for i, s := range cart.Stores {
		subtotal += s.Subtotal()
		body.Stores[i] = openapi.CartStore{
			Store:    openapi.ProductStore{Id: s.ID.String(), Name: s.Name, Slug: s.Slug},
			Items:    make([]openapi.CartItem, len(s.Items)),
			Subtotal: money.Body(s.Subtotal()),
		}

		for j, item := range s.Items {
			body.ItemCount += item.Quantity
			body.Stores[i].Items[j] = h.itemBody(item)
		}
	}

	body.Subtotal = money.Body(subtotal)
	httpx.JSON(c.Writer, http.StatusOK, openapi.CartResponse{Data: body})
}

func (h *Handler) itemBody(i Item) openapi.CartItem {
	body := openapi.CartItem{
		VariantId:   i.VariantID.String(),
		Sku:         i.SKU,
		Attributes:  i.Attributes,
		ProductId:   i.ProductID.String(),
		ProductName: i.ProductName,
		ProductSlug: i.ProductSlug,
		Price:       money.Body(i.Price),
		Quantity:    i.Quantity,
		Total:       money.Body(i.Total()),
		IsSold:      i.IsSold,
	}

	if i.IsSold {
		body.Available = i.Available
	}

	if i.ImageKey != "" {
		body.ImageUrl = new(h.files.PublicURL(i.ImageKey))
	}

	return body
}
