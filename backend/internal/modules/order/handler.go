package order

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/oapi-codegen/runtime/types"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/modules/review"
	"github.com/equinox-jj/Lapak/backend/internal/money"
	"github.com/equinox-jj/Lapak/backend/internal/platform/storage"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

type Handler struct {
	service  *Service
	files    *storage.Storage
	stopping <-chan struct{} // closed when the app stops, to end the streams
	streams  streamCounter
}

func NewHandler(lc fx.Lifecycle, service *Service, files *storage.Storage) *Handler {
	stopping := make(chan struct{})
	lc.Append(fx.StopHook(func() { close(stopping) }))
	return &Handler{service: service, files: files, stopping: stopping}
}

func (h *Handler) ListOrders(c *gin.Context, params openapi.ListOrdersParams) {
	h.list(c, Buyer(httpx.CurrentIdentity(c).UserID), params)
}

func (h *Handler) ListStoreOrders(c *gin.Context, store string, params openapi.ListStoreOrdersParams) {
	storeID, err := uuid.Parse(store)
	if err != nil {
		httpx.Fail(c, ErrOrderNotFound)
		return
	}

	h.list(c, Store(storeID), openapi.ListOrdersParams(params))
}

func (h *Handler) list(c *gin.Context, of Party, params openapi.ListOrdersParams) {
	var (
		v validate.Fields
		f Filter
	)

	limit := v.PageLimit(params.Limit)
	if params.Status != nil {
		if !params.Status.Valid() {
			v.Add(apperr.Field{Name: "status", Code: "INVALID_FORMAT", Message: "Must be the status of an order."})
		}

		f.Status = new(string(*params.Status))
	}

	if params.Cursor != nil {
		id, err := uuid.Parse(*params.Cursor)
		if err != nil {
			v.Add(apperr.Field{Name: "cursor", Code: "INVALID_FORMAT", Message: "Must be a nextCursor of this list."})
		}

		f.BeforeID = &id
	}

	if err := v.Err(); err != nil {
		httpx.Fail(c, err)
		return
	}

	list, more, err := h.service.List(c.Request.Context(), of, f, limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.OrderSummary, len(list))
	for i, o := range list {
		data[i] = openapi.OrderSummary{
			Id:            o.ID.String(),
			OrderNumber:   o.Number,
			Status:        openapi.OrderStatus(o.Status),
			Store:         storeBody(o.Store),
			RecipientName: o.RecipientName,
			ProductName:   o.ProductName,
			ImageUrl:      h.imageURL(o.ImageKey),
			Units:         o.Units,
			Total:         money.Body(o.Total),
			CreatedAt:     o.CreatedAt.UTC(),
		}
	}

	page := httpx.Pagination{Limit: limit, HasMore: more}
	if more {
		page.NextCursor = data[len(data)-1].Id
	}

	httpx.List(c.Writer, data, page)
}

func (h *Handler) GetOrder(c *gin.Context, id string) {
	orderID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrOrderNotFound)
		return
	}

	o, err := h.service.Order(c.Request.Context(), Buyer(httpx.CurrentIdentity(c).UserID), orderID)
	h.write(c, o, err)
}

func (h *Handler) CancelOrder(c *gin.Context, id string) {
	orderID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrOrderNotFound)
		return
	}

	var req openapi.CancelOrderRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	var reason string
	if req.Reason != nil {
		reason = strings.TrimSpace(*req.Reason)
	}

	o, err := h.service.Cancel(c.Request.Context(), httpx.CurrentIdentity(c).UserID, orderID, reason)
	h.write(c, o, err)
}

func (h *Handler) ConfirmDelivery(c *gin.Context, id string) {
	orderID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrOrderNotFound)
		return
	}

	o, err := h.service.ConfirmDelivery(c.Request.Context(), httpx.CurrentIdentity(c).UserID, orderID)
	h.write(c, o, err)
}

func (h *Handler) GetStoreOrder(c *gin.Context, store, id string) {
	storeID, orderID, err := parseIDs(store, id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	o, err := h.service.Order(c.Request.Context(), Store(storeID), orderID)
	h.write(c, o, err)
}

func (h *Handler) GetStoreSummary(c *gin.Context, store string, params openapi.GetStoreSummaryParams) {
	storeID, err := uuid.Parse(store)
	if err != nil {
		httpx.Fail(c, ErrOrderNotFound)
		return
	}

	sales, err := h.service.Sales(c.Request.Context(), storeID, params.From.Time, params.To.Time)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	body := openapi.StoreSummary{
		Revenue:     money.Body(sales.Revenue),
		Orders:      sales.Orders,
		Days:        make([]openapi.DaySales, len(sales.Days)),
		TopProducts: make([]openapi.ProductSales, len(sales.Products)),
	}

	for i, d := range sales.Days {
		body.Days[i] = openapi.DaySales{
			Date:    types.Date{Time: d.Day},
			Revenue: money.Body(d.Revenue),
			Orders:  d.Orders,
		}
	}

	for i, p := range sales.Products {
		body.TopProducts[i] = openapi.ProductSales{
			ProductId: p.ID.String(),
			Name:      p.Name,
			Slug:      p.Slug,
			ImageUrl:  h.imageURL(p.ImageKey),
			Units:     p.Units,
			Sales:     money.Body(p.Amount),
		}
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.StoreSummaryResponse{Data: body})
}

func (h *Handler) AcceptOrder(c *gin.Context, store, id string) {
	storeID, orderID, err := parseIDs(store, id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	o, err := h.service.Accept(c.Request.Context(), storeID, httpx.CurrentIdentity(c).UserID, orderID)
	h.write(c, o, err)
}

func (h *Handler) ShipOrder(c *gin.Context, store, id string) {
	storeID, orderID, err := parseIDs(store, id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	var req openapi.ShipOrderRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	in := ShipInput{Courier: strings.TrimSpace(req.Courier), TrackingNumber: strings.TrimSpace(req.TrackingNumber)}
	if req.Service != nil {
		in.Service = strings.TrimSpace(*req.Service)
	}

	o, err := h.service.Ship(c.Request.Context(), storeID, httpx.CurrentIdentity(c).UserID, orderID, in)
	h.write(c, o, err)
}

func parseIDs(store, order string) (storeID, orderID uuid.UUID, err error) {
	storeID, storeErr := uuid.Parse(store)
	orderID, orderErr := uuid.Parse(order)
	if storeErr != nil || orderErr != nil {
		return uuid.Nil, uuid.Nil, ErrOrderNotFound
	}

	return storeID, orderID, nil
}

// write sends the order, or the error when there is one.
func (h *Handler) write(c *gin.Context, o Order, err error) {
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	body := openapi.Order{
		Id:          o.ID.String(),
		OrderNumber: o.Number,
		CheckoutId:  o.CheckoutID.String(),
		Status:      openapi.OrderStatus(o.Status),
		Store:       storeBody(o.Store),
		Items:       make([]openapi.OrderItem, len(o.Items)),
		ShippingAddress: openapi.OrderAddress{
			RecipientName: o.Address.RecipientName,
			Phone:         o.Address.Phone,
			Line1:         o.Address.Line1,
			City:          o.Address.City,
			Province:      o.Address.Province,
			PostalCode:    o.Address.PostalCode,
		},
		ShippingService: openapi.ShippingService(o.ShippingService),
		Subtotal:        money.Body(o.Subtotal),
		ShippingFee:     money.Body(o.ShippingFee),
		Discount:        money.Body(o.Discount),
		Total:           money.Body(o.Total),
		CreatedAt:       o.CreatedAt.UTC(),
		History:         make([]openapi.OrderEvent, len(o.History)),
		Refunds:         make([]openapi.Refund, len(o.Refunds)),
	}

	for i, item := range o.Items {
		body.Items[i] = openapi.OrderItem{
			Id:          item.ID.String(),
			VariantId:   item.VariantID.String(),
			Attributes:  item.Attributes,
			ProductName: item.ProductName,
			ProductSlug: item.ProductSlug,
			ImageUrl:    h.imageURL(item.ImageKey),
			UnitPrice:   money.Body(item.UnitPrice),
			Quantity:    item.Quantity,
			Total:       money.Body(item.Total()),
		}
		if item.Review != nil {
			body.Items[i].Review = new(review.Body(*item.Review))
		}
	}

	for i, change := range o.History {
		body.History[i] = changeBody(change)
	}

	for i, refund := range o.Refunds {
		body.Refunds[i] = openapi.Refund{
			Amount:    money.Body(refund.Amount),
			Status:    openapi.RefundStatus(refund.Status),
			CreatedAt: refund.CreatedAt.UTC(),
		}
	}

	if s := o.Shipment; s != nil {
		body.Shipment = &openapi.Shipment{
			Courier:        s.Courier,
			Service:        s.Service,
			TrackingNumber: s.TrackingNumber,
			ShippedAt:      s.ShippedAt.UTC(),
		}
		if s.DeliveredAt != nil {
			body.Shipment.DeliveredAt = new(s.DeliveredAt.UTC())
		}
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.OrderResponse{Data: body})
}

func (h *Handler) imageURL(key string) *string {
	if key == "" {
		return nil
	}

	return new(h.files.PublicURL(key))
}

func changeBody(change Change) openapi.OrderEvent {
	return openapi.OrderEvent{
		Status:    openapi.OrderStatus(change.Status),
		By:        openapi.OrderActor(change.By),
		Note:      change.Note,
		CreatedAt: change.CreatedAt.UTC(),
	}
}

func storeBody(s StoreRef) openapi.ProductStore {
	return openapi.ProductStore{Id: s.ID.String(), Name: s.Name, Slug: s.Slug}
}
