package notification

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

func (h *Handler) ListNotifications(c *gin.Context, params openapi.ListNotificationsParams) {
	var v validate.Fields
	f := Filter{OnlyUnread: params.Unread != nil && *params.Unread}
	limit := v.PageLimit(params.Limit)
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

	list, more, err := h.service.List(c.Request.Context(), httpx.CurrentIdentity(c).UserID, f, limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.Notification, len(list))
	for i, n := range list {
		data[i] = openapi.Notification{
			Id:    n.ID.String(),
			Type:  openapi.NotificationType(n.Type),
			Title: n.Title,
			Data: openapi.NotificationData{
				OrderId:    idBody(n.Data.OrderID),
				CheckoutId: idBody(n.Data.CheckoutID),
				StoreId:    idBody(n.Data.StoreID),
				VariantId:  idBody(n.Data.VariantID),
			},
			IsRead:    n.IsRead,
			CreatedAt: n.CreatedAt.UTC(),
		}
	}

	page := httpx.Pagination{Limit: limit, HasMore: more}
	if more {
		page.NextCursor = data[len(data)-1].Id
	}

	httpx.List(c.Writer, data, page)
}

func (h *Handler) ReadNotification(c *gin.Context, id string) {
	notificationID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrNotificationNotFound)
		return
	}

	err = h.service.Read(c.Request.Context(), httpx.CurrentIdentity(c).UserID, notificationID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func (h *Handler) ListNotificationPreferences(c *gin.Context) {
	list, err := h.service.Preferences(c.Request.Context(), httpx.CurrentIdentity(c).UserID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.NotificationPreference, len(list))
	for i, p := range list {
		data[i] = openapi.NotificationPreference{
			Type:    openapi.NotificationType(p.Type),
			Channel: openapi.NotificationChannel(p.Channel),
			Enabled: p.Enabled,
		}
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.NotificationPreferencesResponse{Data: data})
}

func (h *Handler) SetNotificationPreference(c *gin.Context) {
	var req openapi.NotificationPreference
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	var v validate.Fields
	if !req.Type.Valid() {
		v.Add(apperr.Field{
			Name:    "type",
			Code:    "INVALID_FORMAT",
			Message: "Must be order_update, store_order, low_stock or agent_draft.",
		})
	}

	if !req.Channel.Valid() {
		v.Add(apperr.Field{Name: "channel", Code: "INVALID_FORMAT", Message: "Must be in_app, email or push."})
	}

	if err := v.Err(); err != nil {
		httpx.Fail(c, err)
		return
	}

	err := h.service.SetPreference(c.Request.Context(), httpx.CurrentIdentity(c).UserID, Preference{
		Type:    Type(req.Type),
		Channel: Channel(req.Channel),
		Enabled: req.Enabled,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func (h *Handler) SetDeviceToken(c *gin.Context) {
	var req openapi.DeviceTokenRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	if !req.Platform.Valid() {
		httpx.Fail(c, apperr.Validation(apperr.Field{
			Name:    "platform",
			Code:    "INVALID_FORMAT",
			Message: "Must be android or ios.",
		}))
		return
	}

	err := h.service.SetPhone(c.Request.Context(), Phone{
		SessionID: httpx.CurrentIdentity(c).SessionID,
		Token:     req.Token,
		Platform:  string(req.Platform),
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func idBody(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}

	return new(id.String())
}
