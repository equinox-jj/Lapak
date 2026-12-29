package store

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

func (h *Handler) ListStores(c *gin.Context, params openapi.ListStoresParams) {
	filter, limit, err := listQuery(params)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	stores, more, err := h.service.List(c.Request.Context(), filter, limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	page := httpx.Pagination{Limit: limit, HasMore: more}
	if more {
		page.NextCursor = stores[len(stores)-1].ID.String()
	}

	httpx.List(c.Writer, storeBodies(stores), page)
}

func (h *Handler) ReviewStore(c *gin.Context, storeID string, action openapi.StoreReviewAction) {
	id, err := uuid.Parse(storeID)
	if err != nil {
		httpx.Fail(c, ErrStoreNotFound)
		return
	}

	var req openapi.ReviewStoreRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	var reason string
	if req.Reason != nil {
		reason = *req.Reason
	}

	actorID := httpx.CurrentIdentity(c).UserID
	s, err := h.service.Review(c.Request.Context(), actorID, id, string(action), reason)
	writeStore(c, s, err)
}

func listQuery(params openapi.ListStoresParams) (Filter, int, error) {
	var (
		f Filter
		v validate.Fields
	)

	limit := v.PageLimit(params.Limit)
	if params.Status != nil {
		status := string(*params.Status)
		switch status {
		case statusPending, statusApproved, statusRejected, statusSuspended:
		default:
			v.Add(apperr.Field{
				Name:    "status",
				Code:    "INVALID_FORMAT",
				Message: "Must be pending, approved, rejected or suspended.",
			})
		}

		f.Status = &status
	}

	if params.Cursor != nil {
		id, err := uuid.Parse(*params.Cursor)
		if err != nil {
			v.Add(apperr.Field{Name: "cursor", Code: "INVALID_FORMAT", Message: "Must be a nextCursor of this list."})
		}

		f.AfterID = &id
	}

	return f, limit, v.Err()
}
