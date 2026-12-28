package admin

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler { return &Handler{service: service} }

func (h *Handler) ListAuditLogs(c *gin.Context, params openapi.ListAuditLogsParams) {
	filter, limit, err := auditQuery(params)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	logs, more, err := h.service.AuditLogs(c.Request.Context(), filter, limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.AuditLog, len(logs))
	for i, l := range logs {
		if data[i], err = auditBody(l); err != nil {
			httpx.Fail(c, err)
			return
		}
	}

	page := httpx.Pagination{Limit: limit, HasMore: more}
	if more {
		page.NextCursor = data[len(data)-1].Id
	}

	httpx.List(c.Writer, data, page)
}

func auditQuery(params openapi.ListAuditLogsParams) (AuditFilter, int, error) {
	var (
		f AuditFilter
		v validate.Fields
	)

	limit := v.PageLimit(params.Limit)
	if params.Actor != nil {
		id, err := uuid.Parse(*params.Actor)
		if err != nil {
			v.Add(apperr.Field{Name: "actor", Code: "INVALID_FORMAT", Message: "Must be a user ID."})
		}

		f.ActorID = &id
	}

	if params.Entity != nil {
		entityType, id, one := strings.Cut(*params.Entity, ":")
		f.EntityType = &entityType
		if one {
			f.EntityID = &id
		}
	}

	if params.Cursor != nil {
		id, err := strconv.ParseInt(*params.Cursor, 10, 64)
		if err != nil {
			v.Add(apperr.Field{Name: "cursor", Code: "INVALID_FORMAT", Message: "Must be a nextCursor of this list."})
		}

		f.BeforeID = &id
	}

	return f, limit, v.Err()
}

func auditBody(l AuditLog) (openapi.AuditLog, error) {
	body := openapi.AuditLog{
		Id:         strconv.FormatInt(l.ID, 10),
		Action:     l.Action,
		EntityType: l.EntityType,
		EntityId:   l.EntityID,
		CreatedAt:  l.CreatedAt.UTC(),
	}

	if l.ActorID != nil {
		body.Actor = &openapi.AuditActor{Id: l.ActorID.String(), FullName: l.ActorName}
	}

	if l.Changes != nil {
		if err := json.Unmarshal(l.Changes, &body.Changes); err != nil {
			return openapi.AuditLog{}, fmt.Errorf("decode changes of audit entry %d: %w", l.ID, err)
		}
	}

	return body, nil
}
