package checkout

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/modules/auth"
	"github.com/equinox-jj/Lapak/backend/internal/money"
	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/idempotency"
)

type Handler struct {
	service    *Service
	canceller  *Canceller
	idempotent *idempotency.Runner
	webURL     string
}

func NewHandler(
	service *Service,
	canceller *Canceller,
	idempotent *idempotency.Runner,
	cfg config.Config,
) *Handler {
	return &Handler{
		service:    service,
		canceller:  canceller,
		idempotent: idempotent,
		webURL:     strings.TrimSuffix(cfg.WebURL, "/"),
	}
}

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

func (h *Handler) CreateCheckout(c *gin.Context, params openapi.CreateCheckoutParams) {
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

	userID := httpx.CurrentIdentity(c).UserID
	res, err := h.idempotent.Run(c.Request.Context(), idempotency.Request{
		UserID:    userID,
		Key:       params.IdempotencyKey,
		Operation: "POST /v1/checkouts",
		Body:      req,
	}, func(ctx context.Context, tx pgx.Tx) (int, any, error) {
		created, err := h.service.Create(ctx, tx, userID, in)
		if err != nil {
			return 0, nil, err
		}

		return http.StatusCreated, openapi.CheckoutResponse{Data: checkoutBody(created)}, nil
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	// Read the ID back, because a repeat has only the saved response.
	var body openapi.CheckoutResponse
	if err := json.Unmarshal(res.Body, &body); err != nil {
		httpx.Fail(c, fmt.Errorf("decode checkout response: %w", err))
		return
	}

	c.Header("Location", "/v1/checkouts/"+body.Data.Id)
	httpx.JSON(c.Writer, res.Status, body)
}

func (h *Handler) DraftCheckout(c *gin.Context) {
	var req openapi.DraftCheckoutRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	var code string
	if req.VoucherCode != nil {
		code = strings.TrimSpace(*req.VoucherCode)
	}

	draft, err := h.service.Draft(c.Request.Context(), httpx.CurrentIdentity(c).UserID, code)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusCreated, openapi.CheckoutDraftResponse{Data: openapi.CheckoutDraft{
		Id:        draft.ID.String(),
		ReviewUrl: h.webURL + "/checkout/" + draft.ID.String() + "/review",
		ExpiresAt: draft.ExpiresAt.UTC(),
		Preview:   quoteBody(draft.Quote),
	}})
}

func (h *Handler) ConfirmCheckout(c *gin.Context, id string, params openapi.ConfirmCheckoutParams) {
	checkoutID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrCheckoutNotFound)
		return
	}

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

	userID := httpx.CurrentIdentity(c).UserID
	res, err := h.idempotent.Run(c.Request.Context(), idempotency.Request{
		UserID:    userID,
		Key:       params.IdempotencyKey,
		Operation: "POST /v1/checkouts/" + checkoutID.String() + "/confirm",
		Body:      req,
	}, func(ctx context.Context, tx pgx.Tx) (int, any, error) {
		confirmed, err := h.service.Confirm(ctx, tx, userID, checkoutID, in)
		if err != nil {
			return 0, nil, err
		}

		return http.StatusOK, openapi.CheckoutResponse{Data: checkoutBody(confirmed)}, nil
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, res.Status, res.Body)
}

func (h *Handler) GetCheckout(c *gin.Context, id string) {
	checkoutID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrCheckoutNotFound)
		return
	}

	found, err := h.service.Checkout(c.Request.Context(), httpx.CurrentIdentity(c).UserID, checkoutID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.CheckoutResponse{Data: checkoutBody(found)})
}

func (h *Handler) CancelCheckout(c *gin.Context, id string) {
	checkoutID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrCheckoutNotFound)
		return
	}

	err = h.canceller.Cancel(c.Request.Context(), httpx.CurrentIdentity(c).UserID, checkoutID, "")
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func checkoutBody(k Checkout) openapi.Checkout {
	body := openapi.Checkout{
		Id:        k.ID.String(),
		Status:    openapi.CheckoutStatus(k.Status),
		Total:     money.Body(k.Total),
		ExpiresAt: k.ExpiresAt.UTC(),
		Orders:    make([]openapi.CheckoutOrder, len(k.Orders)),
	}
	if k.VoucherCode != "" {
		body.VoucherCode = &k.VoucherCode
	}

	for i, o := range k.Orders {
		body.Orders[i] = openapi.CheckoutOrder{
			Id:              o.ID.String(),
			OrderNumber:     o.Number,
			Status:          openapi.OrderStatus(o.Status),
			Store:           openapi.ProductStore{Id: o.StoreID.String(), Name: o.StoreName, Slug: o.StoreSlug},
			ShippingService: openapi.ShippingService(o.ShippingService),
			Subtotal:        money.Body(o.Subtotal),
			ShippingFee:     money.Body(o.ShippingFee),
			Discount:        money.Body(o.Discount),
			Total:           money.Body(o.Total),
		}
	}

	return body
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
		Discount:    money.Body(q.Discount()),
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
			Discount:        money.Body(s.Discount),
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
