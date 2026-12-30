package review

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

type Handler struct{ service *Service }

func NewHandler(service *Service) *Handler { return &Handler{service: service} }

func (h *Handler) ReviewItem(c *gin.Context, id string) {
	itemID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrItemNotFound)
		return
	}

	var req openapi.ReviewItemRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	in := Input{Rating: req.Rating}
	if req.Comment != nil {
		in.Comment = strings.TrimSpace(*req.Comment)
	}

	r, err := h.service.Create(c.Request.Context(), httpx.CurrentIdentity(c).UserID, itemID, in)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	// There is no route for one review, so there is no Location.
	httpx.JSON(c.Writer, http.StatusCreated, openapi.ReviewResponse{Data: Body(r)})
}

func (h *Handler) ReplyToReview(c *gin.Context, store, id string) {
	storeID, storeErr := uuid.Parse(store)
	reviewID, reviewErr := uuid.Parse(id)
	if storeErr != nil || reviewErr != nil {
		httpx.Fail(c, ErrReviewNotFound)
		return
	}

	var req openapi.ReplyToReviewRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	r, err := h.service.Reply(c.Request.Context(), storeID, reviewID, strings.TrimSpace(req.Reply))
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.ReviewResponse{Data: Body(r)})
}

func (h *Handler) ListProductReviews(c *gin.Context, slug string, params openapi.ListProductReviewsParams) {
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

	list, more, err := h.service.List(c.Request.Context(), slug, beforeID, limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.ProductReview, len(list))
	for i, r := range list {
		data[i] = openapi.ProductReview{
			Id:          r.ID.String(),
			AuthorName:  publicName(r.AuthorName),
			Rating:      r.Rating,
			Comment:     r.Comment,
			SellerReply: r.SellerReply,
			CreatedAt:   r.CreatedAt.UTC(),
		}
	}

	page := httpx.Pagination{Limit: limit, HasMore: more}
	if more {
		page.NextCursor = data[len(data)-1].Id
	}

	httpx.List(c.Writer, data, page)
}

// Body is also for the review in an order item.
func Body(r Review) openapi.Review {
	return openapi.Review{
		Id:          r.ID.String(),
		Rating:      r.Rating,
		Comment:     r.Comment,
		SellerReply: r.SellerReply,
		CreatedAt:   r.CreatedAt.UTC(),
	}
}
