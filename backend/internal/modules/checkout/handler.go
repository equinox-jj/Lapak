package checkout

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/modules/auth"
	"github.com/equinox-jj/Lapak/backend/internal/money"
)

type Handler struct{ service *Service }

func NewHandler(service *Service) *Handler { return &Handler{service: service} }

func (h *Handler) PreviewCheckout(c *gin.Context) {
	var req openapi.CheckoutRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	in, err := input(req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	quote, err := h.service.Preview(c.Request.Context(), httpx.CurrentIdentity(c).UserID, in)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.CheckoutPreviewResponse{Data: quoteBody(quote)})
}

func input(req openapi.CheckoutRequest) (Input, error) {
	var in Input
	if req.AddressId != "" {
		id, err := uuid.Parse(req.AddressId)
		if err != nil {
			return Input{}, auth.ErrAddressNotFound
		}

		in.AddressID = id
	}

	if req.Shipping != nil {
		for _, s := range *req.Shipping {
			storeID, _ := uuid.Parse(s.StoreId) // zero is not in the cart, which the service refuses
			in.Shipping = append(in.Shipping, ShippingChoice{StoreID: storeID, Service: string(s.Service)})
		}
	}

	if req.VoucherCode != nil {
		in.VoucherCode = strings.TrimSpace(*req.VoucherCode)
	}

	return in, nil
}

func quoteBody(q Quote) openapi.CheckoutPreview {
	body := openapi.CheckoutPreview{
		Stores:      make([]openapi.CheckoutPreviewStore, len(q.Stores)),
		Subtotal:    money.Body(q.Subtotal()),
		ShippingFee: money.Body(q.ShippingFee()),
		Total:       money.Body(q.Total()),
	}

	for i, s := range q.Stores {
		store := openapi.CheckoutPreviewStore{
			Store:           openapi.ProductStore{Id: s.ID.String(), Name: s.Name, Slug: s.Slug},
			Items:           make([]openapi.CheckoutPreviewItem, len(s.Items)),
			ShippingOptions: make([]openapi.ShippingOption, len(s.Options)),
			ShippingService: openapi.ShippingService(s.Shipping.Service),
			Subtotal:        money.Body(s.Subtotal()),
			ShippingFee:     money.Body(s.Shipping.Fee),
			Total:           money.Body(s.Total()),
		}

		for j, item := range s.Items {
			store.Items[j] = openapi.CheckoutPreviewItem{
				VariantId:   item.VariantID.String(),
				ProductName: item.ProductName,
				Price:       money.Body(item.Price),
				Quantity:    item.Quantity,
				Total:       money.Body(item.Total()),
			}
		}

		for j, o := range s.Options {
			store.ShippingOptions[j] = openapi.ShippingOption{
				Service: openapi.ShippingService(o.Service),
				Fee:     money.Body(o.Fee),
				MinDays: o.MinDays,
				MaxDays: o.MaxDays,
			}
		}

		body.Stores[i] = store
	}

	return body
}
