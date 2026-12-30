package voucher

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/money"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

var errStoreNotFound = apperr.New("STORE_NOT_FOUND", "This store does not exist.")

type Handler struct{ service *Service }

func NewHandler(service *Service) *Handler { return &Handler{service: service} }

func (h *Handler) ListStoreVouchers(c *gin.Context, store string, params openapi.ListStoreVouchersParams) {
	storeID, err := uuid.Parse(store)
	if err != nil {
		httpx.Fail(c, errStoreNotFound)
		return
	}

	h.list(c, &storeID, openapi.ListVouchersParams(params))
}

func (h *Handler) ListVouchers(c *gin.Context, params openapi.ListVouchersParams) {
	h.list(c, nil, params)
}

func (h *Handler) list(c *gin.Context, storeID *uuid.UUID, params openapi.ListVouchersParams) {
	var (
		v        validate.Fields
		beforeID *uuid.UUID
	)

	limit := v.PageLimit(params.Limit)
	if params.Cursor != nil {
		id, err := uuid.Parse(*params.Cursor)
		if err != nil {
			v.Add(apperr.Field{Name: "cursor", Code: "INVALID_FORMAT", Message: "Must be a nextCursor of this list."})
		}

		beforeID = &id
	}

	if err := v.Err(); err != nil {
		httpx.Fail(c, err)
		return
	}

	list, more, err := h.service.List(c.Request.Context(), storeID, beforeID, limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.Voucher, len(list))
	for i, voucher := range list {
		data[i] = voucherBody(voucher)
	}

	page := httpx.Pagination{Limit: limit, HasMore: more}
	if more {
		page.NextCursor = data[len(data)-1].Id
	}

	httpx.List(c.Writer, data, page)
}

func (h *Handler) CreateStoreVoucher(c *gin.Context, store string) {
	storeID, err := uuid.Parse(store)
	if err != nil {
		httpx.Fail(c, errStoreNotFound)
		return
	}

	h.create(c, func(in Input) (Voucher, error) {
		return h.service.CreateForStore(c.Request.Context(), storeID, in)
	})
}

func (h *Handler) CreateVoucher(c *gin.Context) {
	h.create(c, func(in Input) (Voucher, error) {
		return h.service.CreateForPlatform(c.Request.Context(), httpx.CurrentIdentity(c).UserID, in)
	})
}

func (h *Handler) create(c *gin.Context, do func(Input) (Voucher, error)) {
	var req openapi.CreateVoucherRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	v, err := do(Input{
		Code:         req.Code,
		PercentOff:   req.PercentOff,
		AmountOff:    amount(req.AmountOff),
		MaxDiscount:  amount(req.MaxDiscount),
		MinSpend:     amount(req.MinSpend),
		UsageLimit:   req.UsageLimit,
		PerUserLimit: req.PerUserLimit,
		StartsAt:     req.StartsAt,
		EndsAt:       req.EndsAt,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	// There is no route for one voucher, so there is no Location.
	httpx.JSON(c.Writer, http.StatusCreated, openapi.VoucherResponse{Data: voucherBody(v)})
}

func (h *Handler) EndStoreVoucher(c *gin.Context, store, id string) {
	storeID, err := uuid.Parse(store)
	if err != nil {
		httpx.Fail(c, errStoreNotFound)
		return
	}

	h.end(c, id, func(voucherID uuid.UUID) (Voucher, error) {
		return h.service.EndForStore(c.Request.Context(), storeID, voucherID)
	})
}

func (h *Handler) EndVoucher(c *gin.Context, id string) {
	h.end(c, id, func(voucherID uuid.UUID) (Voucher, error) {
		return h.service.EndForPlatform(c.Request.Context(), httpx.CurrentIdentity(c).UserID, voucherID)
	})
}

func (h *Handler) end(c *gin.Context, id string, do func(uuid.UUID) (Voucher, error)) {
	voucherID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrVoucherNotFound)
		return
	}

	v, err := do(voucherID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.VoucherResponse{Data: voucherBody(v)})
}

func amount(m *openapi.Money) *money.Input {
	if m == nil {
		return nil
	}

	return &money.Input{Amount: m.Amount, Currency: m.Currency}
}

func voucherBody(v Voucher) openapi.Voucher {
	body := openapi.Voucher{
		Id:           v.ID.String(),
		Code:         v.Code,
		MinSpend:     money.Body(v.MinSpend),
		UsageLimit:   v.UsageLimit,
		UsedCount:    v.UsedCount,
		PerUserLimit: v.PerUserLimit,
		StartsAt:     v.StartsAt.UTC(),
		EndsAt:       v.EndsAt.UTC(),
	}
	if v.PercentOff > 0 {
		body.PercentOff = &v.PercentOff
	} else {
		body.AmountOff = new(money.Body(v.AmountOff))
	}

	if v.MaxDiscount != nil {
		body.MaxDiscount = new(money.Body(*v.MaxDiscount))
	}

	return body
}
