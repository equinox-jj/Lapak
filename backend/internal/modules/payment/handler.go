package payment

import (
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/modules/checkout"
	"github.com/equinox-jj/Lapak/backend/internal/platform/idempotency"
)

const maxWebhookBody = 1 << 16

type Handler struct{ service *Service }

func NewHandler(service *Service) *Handler { return &Handler{service: service} }

func (h *Handler) PayCheckout(c *gin.Context, id string, params openapi.PayCheckoutParams) {
	checkoutID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, checkout.ErrCheckoutNotFound)
		return
	}

	key, err := idempotency.ParseKey(params.IdempotencyKey)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	var req openapi.PayCheckoutRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	if !req.Method.Valid() {
		httpx.Fail(c, apperr.Validation(apperr.Field{
			Name:    "method",
			Code:    "INVALID_FORMAT",
			Message: "Must be qris, bank_transfer or ewallet.",
		}))
		return
	}

	userID := httpx.CurrentIdentity(c).UserID
	p, err := h.service.Pay(c.Request.Context(), userID, checkoutID, key, string(req.Method))
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.PaymentResponse{Data: openapi.Payment{
		PaymentId:  p.ID.String(),
		Status:     openapi.PaymentStatus(p.Status),
		PaymentUrl: p.URL,
	}})
}

// ReceivePaymentWebhook passes on the exact bytes, because the signature covers
// them.
func (h *Handler) ReceivePaymentWebhook(c *gin.Context, provider string) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxWebhookBody))
	if err != nil {
		httpx.Fail(c, ErrInvalidEvent)
		return
	}

	if err := h.service.HandleWebhook(c.Request.Context(), provider, c.Request.Header, body); err != nil {
		httpx.Fail(c, err)
		return
	}

	var res openapi.WebhookResponse
	res.Data.Received = true
	httpx.JSON(c.Writer, http.StatusOK, res)
}
