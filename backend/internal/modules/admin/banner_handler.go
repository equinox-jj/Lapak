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

func (h *Handler) ListActiveBanners(c *gin.Context) {
	banners, err := h.service.ActiveBanners(c.Request.Context())
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.BannersResponse{Data: bannerBodies(banners)})
}

func (h *Handler) ListBanners(c *gin.Context, params openapi.ListBannersParams) {
	var (
		v       validate.Fields
		afterID *uuid.UUID
	)

	limit := v.PageLimit(params.Limit)
	if params.Cursor != nil {
		id, err := uuid.Parse(*params.Cursor)
		if err != nil {
			v.Add(apperr.Field{Name: "cursor", Code: "INVALID_FORMAT", Message: "Must be a nextCursor of this list."})
		}

		afterID = &id
	}

	if err := v.Err(); err != nil {
		httpx.Fail(c, err)
		return
	}

	banners, more, err := h.service.Banners(c.Request.Context(), afterID, limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := bannerBodies(banners)
	page := httpx.Pagination{Limit: limit, HasMore: more}
	if more {
		page.NextCursor = data[len(data)-1].Id
	}

	httpx.List(c.Writer, data, page)
}

func (h *Handler) CreateBanner(c *gin.Context) {
	var req openapi.CreateBannerRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	in := BannerInput{ImageURL: req.ImageUrl, StartsAt: req.StartsAt, EndsAt: req.EndsAt}
	if req.LinkUrl != nil {
		in.LinkURL = *req.LinkUrl
	}

	if req.Position != nil {
		in.Position = *req.Position
	}

	b, err := h.service.CreateBanner(c.Request.Context(), httpx.CurrentIdentity(c).UserID, in)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	// There is no route for one banner, so there is no Location.
	httpx.JSON(c.Writer, http.StatusCreated, openapi.BannerResponse{Data: bannerBody(b)})
}

func (h *Handler) DeleteBanner(c *gin.Context, id string) {
	bannerID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrBannerNotFound)
		return
	}

	err = h.service.DeleteBanner(c.Request.Context(), httpx.CurrentIdentity(c).UserID, bannerID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func bannerBodies(banners []Banner) []openapi.Banner {
	data := make([]openapi.Banner, len(banners))
	for i, b := range banners {
		data[i] = bannerBody(b)
	}

	return data
}

func bannerBody(b Banner) openapi.Banner {
	body := openapi.Banner{Id: b.ID.String(), ImageUrl: b.ImageURL, Position: b.Position}
	if b.LinkURL != "" {
		body.LinkUrl = &b.LinkURL
	}

	if b.StartsAt != nil {
		body.StartsAt = new(b.StartsAt.UTC())
	}

	if b.EndsAt != nil {
		body.EndsAt = new(b.EndsAt.UTC())
	}

	return body
}
