package catalog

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

func (h *Handler) ListProducts(c *gin.Context, params openapi.ListProductsParams) {
	var v validate.Fields
	limit := v.PageLimit(params.Limit)
	search := Search{
		Query:        params.Q,
		CategorySlug: params.Category,
		StoreSlug:    params.Store,
		MinPrice:     params.MinPrice,
		MaxPrice:     params.MaxPrice,
		Sort:         sortNewest,
	}
	if params.Sort != nil {
		search.Sort = string(*params.Sort)
	}

	if params.Cursor != nil {
		id, err := uuid.Parse(*params.Cursor)
		if err != nil {
			v.Add(apperr.Field{Name: "cursor", Code: "INVALID_FORMAT", Message: "Must be a nextCursor of this list."})
		}

		search.AfterID = &id
	}

	listings, more, err := h.service.SearchProducts(c.Request.Context(), &v, search, limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	page := httpx.Pagination{Limit: limit, HasMore: more}
	if more {
		page.NextCursor = listings[len(listings)-1].ID.String()
	}

	httpx.List(c.Writer, h.listingBodies(listings), page)
}

func (h *Handler) SuggestProducts(c *gin.Context, params openapi.SuggestProductsParams) {
	names, err := h.service.SuggestProducts(c.Request.Context(), params.Q)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.SuggestionsResponse{Data: names})
}

func (h *Handler) GetProduct(c *gin.Context, slug string) {
	p, err := h.service.Listing(c.Request.Context(), slug)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	body := openapi.Product{
		Id:         p.ID.String(),
		CategoryId: p.CategoryID.String(),
		Name:       p.Name,
		Slug:       p.Slug,
		Store:      storeRefBody(p.Store),
		Variants:   make([]openapi.ProductVariant, len(p.Variants)),
		Images:     h.imageBodies(p.Images),

		RatingCount: p.Rating.Count,
	}
	if p.Rating.Count > 0 {
		body.RatingAverage = &p.Rating.Average
	}

	if p.Description != "" {
		body.Description = &p.Description
	}

	for i, v := range p.Variants {
		body.Variants[i] = openapi.ProductVariant{
			Id:         v.ID.String(),
			Sku:        v.SKU,
			Attributes: v.Attributes,
			Price:      money.Body(v.Price),
			Available:  v.Available,
		}
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.ProductResponse{Data: body})
}

func (h *Handler) ListSimilarProducts(c *gin.Context, slug string) {
	listings, err := h.service.SimilarProducts(c.Request.Context(), slug)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.ProductSummariesResponse{Data: h.listingBodies(listings)})
}

func (h *Handler) listingBodies(listings []Listing) []openapi.ProductSummary {
	data := make([]openapi.ProductSummary, len(listings))
	for i, l := range listings {
		data[i] = openapi.ProductSummary{
			Id:       l.ID.String(),
			Name:     l.Name,
			Slug:     l.Slug,
			Price:    money.Body(l.Price),
			ImageUrl: h.files.PublicURL(l.ImageKey),
			Store:    storeRefBody(l.Store),
			SoldOut:  !l.InStock,
		}
	}

	return data
}

func (h *Handler) imageBodies(images []Image) []openapi.ProductImage {
	data := make([]openapi.ProductImage, len(images))
	for i, image := range images {
		data[i] = openapi.ProductImage{
			Key:      image.Key,
			Url:      h.files.PublicURL(image.Key),
			Position: image.Position,
		}
	}

	return data
}

func storeRefBody(s StoreRef) openapi.ProductStore {
	return openapi.ProductStore{Id: s.ID.String(), Name: s.Name, Slug: s.Slug}
}
