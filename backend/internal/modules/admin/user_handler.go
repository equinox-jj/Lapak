package admin

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

func (h *Handler) ListUsers(c *gin.Context, params openapi.ListUsersParams) {
	var (
		v        validate.Fields
		q        string
		beforeID *uuid.UUID
	)

	limit := v.PageLimit(params.Limit)
	if params.Q != nil {
		q = *params.Q
	}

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

	users, more, err := h.service.Users(c.Request.Context(), q, beforeID, limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.AdminUser, len(users))
	for i, u := range users {
		data[i] = userBody(u)
	}

	page := httpx.Pagination{Limit: limit, HasMore: more}
	if more {
		page.NextCursor = data[len(data)-1].Id
	}

	httpx.List(c.Writer, data, page)
}

func (h *Handler) UpdateUser(c *gin.Context, id string) {
	userID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrUserNotFound)
		return
	}

	var req openapi.UpdateUserRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	actorID := httpx.CurrentIdentity(c).UserID
	user, err := h.service.SetUserStatus(c.Request.Context(), actorID, userID, string(req.Status))
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.AdminUserResponse{Data: userBody(user)})
}

func userBody(u User) openapi.AdminUser {
	return openapi.AdminUser{
		Id:            u.ID.String(),
		Email:         u.Email,
		FullName:      u.FullName,
		EmailVerified: u.EmailVerified,
		Status:        openapi.UserStatus(u.Status),
		CreatedAt:     u.CreatedAt.UTC(),
	}
}
