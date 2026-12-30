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

func (h *Handler) ListStoreProducts(c *gin.Context, store string, params openapi.ListStoreProductsParams) {
	storeID, err := parseID(store, ErrProductNotFound)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	var v validate.Fields
	filter, limit := productQuery(&v, params.Status, params.Limit, params.Cursor)
	if err := v.Err(); err != nil {
		httpx.Fail(c, err)
		return
	}

	products, more, err := h.service.StoreProducts(c.Request.Context(), storeID, filter, limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.StoreProduct, len(products))
	for i, p := range products {
		data[i] = h.productBody(p)
	}

	page := httpx.Pagination{Limit: limit, HasMore: more}
	if more {
		page.NextCursor = data[len(data)-1].Id
	}

	httpx.List(c.Writer, data, page)
}

func (h *Handler) CreateProduct(c *gin.Context, store string) {
	storeID, err := parseID(store, ErrProductNotFound)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	var req openapi.CreateProductRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	in := ProductInput{Name: req.Name}
	if in.CategoryID, err = parseCategoryID(req.CategoryId); err != nil {
		httpx.Fail(c, err)
		return
	}

	if req.Description != nil {
		in.Description = *req.Description
	}

	if req.Variants != nil {
		for _, v := range *req.Variants {
			in.Variants = append(in.Variants, variantInput(v))
		}
	}

	p, err := h.service.CreateProduct(c.Request.Context(), storeID, in)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Header("Location", "/v1/stores/"+storeID.String()+"/products/"+p.ID.String())
	httpx.JSON(c.Writer, http.StatusCreated, openapi.StoreProductResponse{Data: h.productBody(p)})
}

func (h *Handler) UpdateProduct(c *gin.Context, store, product string) {
	storeID, id, err := parseIDs(store, product, ErrProductNotFound)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	var req openapi.UpdateProductRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	changes := ProductChanges{Name: req.Name, Description: req.Description, Status: (*string)(req.Status)}
	if req.CategoryId != nil {
		categoryID, err := parseCategoryID(*req.CategoryId)
		if err != nil {
			httpx.Fail(c, err)
			return
		}

		changes.CategoryID = &categoryID
	}

	p, err := h.service.UpdateProduct(c.Request.Context(), storeID, id, changes)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.StoreProductResponse{Data: h.productBody(p)})
}

func (h *Handler) CreateVariant(c *gin.Context, store, product string) {
	storeID, productID, err := parseIDs(store, product, ErrProductNotFound)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	var req openapi.CreateVariantRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	v, err := h.service.CreateVariant(c.Request.Context(), storeID, productID, variantInput(req))
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Header("Location", "/v1/stores/"+storeID.String()+"/variants/"+v.ID.String())
	httpx.JSON(c.Writer, http.StatusCreated, openapi.StoreVariantResponse{Data: variantBody(v)})
}

func (h *Handler) UpdateVariant(c *gin.Context, store, variant string) {
	storeID, id, err := parseIDs(store, variant, ErrVariantNotFound)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	var req openapi.UpdateVariantRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	changes := VariantChanges{IsActive: req.IsActive, LowStockThreshold: req.LowStockThreshold}
	if req.Price != nil {
		changes.Price = &money.Input{Amount: req.Price.Amount, Currency: req.Price.Currency}
	}

	v, err := h.service.UpdateVariant(c.Request.Context(), storeID, id, changes)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.StoreVariantResponse{Data: variantBody(v)})
}

func productQuery(
	v *validate.Fields,
	statusParam *openapi.ProductStatus,
	limitParam *int,
	cursor *string,
) (ProductFilter, int) {
	var f ProductFilter
	limit := v.PageLimit(limitParam)
	if statusParam != nil {
		status := string(*statusParam)
		switch status {
		case statusDraft, statusActive, statusArchived, statusBlocked:
		default:
			v.Add(apperr.Field{
				Name:    "status",
				Code:    "INVALID_FORMAT",
				Message: "Must be draft, active, archived or blocked.",
			})
		}

		f.Status = &status
	}

	if cursor != nil {
		id, err := uuid.Parse(*cursor)
		if err != nil {
			v.Add(apperr.Field{Name: "cursor", Code: "INVALID_FORMAT", Message: "Must be a nextCursor of this list."})
		}

		f.BeforeID = &id
	}

	return f, limit
}

// parseIDs reads the store and the ID of something in it.
func parseIDs(store, id string, notFound error) (storeID, itemID uuid.UUID, err error) {
	if storeID, err = parseID(store, notFound); err != nil {
		return uuid.Nil, uuid.Nil, err
	}

	itemID, err = parseID(id, notFound)
	return storeID, itemID, err
}

func parseID(s string, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, notFound
	}

	return id, nil
}

// parseCategoryID returns zero for an empty ID, which the service refuses along
// with other invalid fields.
func parseCategoryID(s string) (uuid.UUID, error) {
	if s == "" {
		return uuid.Nil, nil
	}

	return parseID(s, ErrCategoryNotFound)
}

func variantInput(req openapi.CreateVariantRequest) VariantInput {
	in := VariantInput{
		SKU:         req.Sku,
		Price:       money.Input{Amount: req.Price.Amount, Currency: req.Price.Currency},
		WeightGrams: req.WeightGrams,
	}
	if req.Attributes != nil {
		in.Attributes = *req.Attributes
	}

	return in
}

func (h *Handler) productBody(p Product) openapi.StoreProduct {
	body := openapi.StoreProduct{
		Id:          p.ID.String(),
		CategoryId:  p.CategoryID.String(),
		BlockReason: p.BlockReason,
		Name:        p.Name,
		Slug:        p.Slug,
		Status:      openapi.ProductStatus(p.Status),
		Variants:    make([]openapi.StoreVariant, len(p.Variants)),
		Images:      h.imageBodies(p.Images),
		CreatedAt:   p.CreatedAt.UTC(),
		UpdatedAt:   p.UpdatedAt.UTC(),
	}

	if p.Description != "" {
		body.Description = &p.Description
	}

	for i, v := range p.Variants {
		body.Variants[i] = variantBody(v)
	}

	return body
}

func variantBody(v Variant) openapi.StoreVariant {
	return openapi.StoreVariant{
		Id:                v.ID.String(),
		Sku:               v.SKU,
		Attributes:        v.Attributes,
		Price:             money.Body(v.Price),
		WeightGrams:       v.WeightGrams,
		IsActive:          v.IsActive,
		LowStockThreshold: v.LowStockThreshold,
	}
}
