package catalog

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

// Search returns at most maxRows visible products. A nil categoryIDs means every
// category; the category slug in the search is ignored.
func (r *Repository) Search(ctx context.Context, in Search, categoryIDs []uuid.UUID, maxRows int) ([]Listing, error) {
	params := db.SearchNewestParams{
		Query:       in.Query,
		CategoryIds: categoryIDs,
		StoreSlug:   in.StoreSlug,
		MinPrice:    in.MinPrice,
		MaxPrice:    in.MaxPrice,
		AfterID:     in.AfterID,
		MaxRows:     int64(maxRows),
	}

	var (
		listings []Listing
		err      error
	)

	switch in.Sort {
	case sortPriceAsc:
		var rows []db.SearchCheapestRow
		rows, err = r.queries.SearchCheapest(ctx, db.SearchCheapestParams(params))
		for _, row := range rows {
			listings = append(listings, toListing(db.SearchNewestRow(row)))
		}
	case sortPriceDesc:
		var rows []db.SearchPriciestRow
		rows, err = r.queries.SearchPriciest(ctx, db.SearchPriciestParams(params))
		for _, row := range rows {
			listings = append(listings, toListing(db.SearchNewestRow(row)))
		}
	default:
		var rows []db.SearchNewestRow
		rows, err = r.queries.SearchNewest(ctx, params)
		for _, row := range rows {
			listings = append(listings, toListing(row))
		}
	}

	if err != nil {
		return nil, fmt.Errorf("search products: %w", err)
	}

	return listings, nil
}

// CategoryBranch returns a category and everything below it, or an empty slice
// when there is no such category.
func (r *Repository) CategoryBranch(ctx context.Context, slug string) ([]uuid.UUID, error) {
	ids, err := r.queries.ListCategoryBranch(ctx, slug)
	if err != nil {
		return nil, fmt.Errorf("list category branch: %w", err)
	}

	return ids, nil
}

// Listing returns ErrProductNotFound unless the product is visible. It has no
// variants, images and rating yet.
func (r *Repository) Listing(ctx context.Context, slug string) (ListingDetail, error) {
	row, err := r.queries.GetVisibleProduct(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return ListingDetail{}, ErrProductNotFound
	}
	if err != nil {
		return ListingDetail{}, fmt.Errorf("get visible product: %w", err)
	}

	return ListingDetail{
		ID:          row.ID,
		CategoryID:  row.CategoryID,
		Name:        row.Name,
		Slug:        row.Slug,
		Description: row.Description,
		Store:       StoreRef{ID: row.StoreID, Name: row.StoreName, Slug: row.StoreSlug},
	}, nil
}

// AddListingDetails fills in the active variants with their stock, the images and
// the rating.
func (r *Repository) AddListingDetails(ctx context.Context, p *ListingDetail) error {
	variants, err := r.queries.ListAvailableVariants(ctx, p.ID)
	if err != nil {
		return fmt.Errorf("list available variants: %w", err)
	}

	for _, row := range variants {
		v, err := toVariant(row.ProductVariant)
		if err != nil {
			return err
		}

		p.Variants = append(p.Variants, ListingVariant{Variant: v, Available: int(row.Available)})
	}

	images, err := r.queries.ListImages(ctx, []uuid.UUID{p.ID})
	if err != nil {
		return fmt.Errorf("list images: %w", err)
	}

	for _, row := range images {
		p.Images = append(p.Images, Image{Key: row.ObjectKey, Position: int(row.Position)})
	}

	rating, err := r.queries.GetProductRating(ctx, p.ID)
	if err != nil {
		return fmt.Errorf("get product rating: %w", err)
	}

	p.Rating = Rating{Average: rating.Average, Count: int(rating.Reviews)}

	return nil
}

// SuggestNames returns at most maxRows names of visible products. The query is a
// PostgreSQL tsquery.
func (r *Repository) SuggestNames(ctx context.Context, query string, maxRows int) ([]string, error) {
	names, err := r.queries.SuggestNames(ctx, db.SuggestNamesParams{PrefixQuery: query, MaxRows: int64(maxRows)})
	if err != nil {
		return nil, fmt.Errorf("suggest names: %w", err)
	}

	return names, nil
}

func toListing(row db.SearchNewestRow) Listing {
	return Listing{
		ID:       row.ID,
		Name:     row.Name,
		Slug:     row.Slug,
		Price:    row.MinPrice,
		ImageKey: row.ImageKey,
		Store:    StoreRef{ID: row.StoreID, Name: row.StoreName, Slug: row.StoreSlug},
		InStock:  row.InStock,
	}
}
