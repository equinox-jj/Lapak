package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

// InsertProduct adds a draft without variants. It reports false when the slug is
// taken, and returns ErrCategoryNotFound when there is no such category.
func (r *Repository) InsertProduct(
	ctx context.Context,
	tx pgx.Tx,
	storeID uuid.UUID,
	p Product,
) (Product, bool, error) {
	row, err := r.queries.WithTx(tx).InsertProduct(ctx, db.InsertProductParams{
		StoreID:     storeID,
		CategoryID:  p.CategoryID,
		Name:        p.Name,
		Slug:        p.Slug,
		Description: p.Description,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Product{}, false, nil
	}
	if err != nil {
		return Product{}, false, productError("insert product", err)
	}

	return toProduct(db.LockProductRow(row)), true, nil
}

// LockProduct returns a product of the store and lets no other transaction
// change it or its variants until this one ends. It returns ErrProductNotFound
// for products of other stores too.
func (r *Repository) LockProduct(ctx context.Context, tx pgx.Tx, storeID, id uuid.UUID) (Product, error) {
	q := r.queries.WithTx(tx)
	row, err := q.LockProduct(ctx, db.LockProductParams{ID: id, StoreID: storeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Product{}, ErrProductNotFound
	}
	if err != nil {
		return Product{}, fmt.Errorf("lock product: %w", err)
	}

	products := []Product{toProduct(row)}
	if err := addDetails(ctx, q, products); err != nil {
		return Product{}, err
	}

	return products[0], nil
}

// StoreProducts returns at most maxRows products, newest first.
func (r *Repository) StoreProducts(
	ctx context.Context,
	storeID uuid.UUID,
	f ProductFilter,
	maxRows int,
) ([]Product, error) {
	rows, err := r.queries.ListStoreProducts(ctx, db.ListStoreProductsParams{
		StoreID:  storeID,
		Status:   f.Status,
		BeforeID: f.BeforeID,
		MaxRows:  int64(maxRows),
	})
	if err != nil {
		return nil, fmt.Errorf("list store products: %w", err)
	}

	products := make([]Product, len(rows))
	for i, row := range rows {
		products[i] = toProduct(db.LockProductRow(row))
	}

	if err := addDetails(ctx, r.queries, products); err != nil {
		return nil, err
	}

	return products, nil
}

// AllProducts returns at most maxRows products of every store, newest first. A
// nil query means every product.
func (r *Repository) AllProducts(
	ctx context.Context,
	query *string,
	f ProductFilter,
	maxRows int,
) ([]StoredProduct, error) {
	rows, err := r.queries.ListAdminProducts(ctx, db.ListAdminProductsParams{
		Query:    query,
		Status:   f.Status,
		BeforeID: f.BeforeID,
		MaxRows:  int64(maxRows),
	})
	if err != nil {
		return nil, fmt.Errorf("list all products: %w", err)
	}

	products := make([]Product, len(rows))
	for i, row := range rows {
		products[i] = Product{
			ID:          row.ID,
			CategoryID:  row.CategoryID,
			Name:        row.Name,
			Slug:        row.Slug,
			Description: row.Description,
			Status:      row.Status,
			BlockReason: row.BlockReason,
			CreatedAt:   row.CreatedAt,
			UpdatedAt:   row.UpdatedAt,
		}
	}

	if err := addDetails(ctx, r.queries, products); err != nil {
		return nil, err
	}

	stored := make([]StoredProduct, len(rows))
	for i, row := range rows {
		stored[i] = StoredProduct{
			Product: products[i],
			Store:   StoreRef{ID: row.StoreID, Name: row.StoreName, Slug: row.StoreSlug},
		}
	}

	return stored, nil
}

// UpdateProduct saves the category, name, description and status. It returns
// ErrCategoryNotFound when there is no such category.
func (r *Repository) UpdateProduct(ctx context.Context, tx pgx.Tx, p Product) (Product, error) {
	updatedAt, err := r.queries.WithTx(tx).UpdateProduct(ctx, db.UpdateProductParams{
		ID:          p.ID,
		CategoryID:  p.CategoryID,
		Name:        p.Name,
		Description: p.Description,
		Status:      p.Status,
	})
	if err != nil {
		return Product{}, productError("update product", err)
	}

	p.UpdatedAt = updatedAt
	return p, nil
}

// InsertVariant returns ErrSKUTaken when the SKU is not unique.
func (r *Repository) InsertVariant(ctx context.Context, tx pgx.Tx, productID uuid.UUID, v Variant) (Variant, error) {
	attributes, err := json.Marshal(v.Attributes)
	if err != nil {
		return Variant{}, fmt.Errorf("encode variant attributes: %w", err)
	}

	row, err := r.queries.WithTx(tx).InsertVariant(ctx, db.InsertVariantParams{
		ProductID:   productID,
		Sku:         v.SKU,
		Attributes:  attributes,
		Price:       v.Price,
		WeightGrams: int32(v.WeightGrams), //nolint:gosec // at most maxWeightGrams
	})
	if err != nil {
		return Variant{}, productError("insert variant", err)
	}

	return toVariant(row)
}

// VariantProduct returns the product of a variant, or ErrVariantNotFound unless
// it belongs to the store.
func (r *Repository) VariantProduct(ctx context.Context, tx pgx.Tx, storeID, variantID uuid.UUID) (uuid.UUID, error) {
	id, err := r.queries.WithTx(tx).GetVariantProduct(ctx, db.GetVariantProductParams{
		VariantID: variantID,
		StoreID:   storeID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrVariantNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("get product of variant: %w", err)
	}

	return id, nil
}

// UpdateVariant saves the price and whether the variant is active.
func (r *Repository) UpdateVariant(ctx context.Context, tx pgx.Tx, v Variant) error {
	err := r.queries.WithTx(tx).UpdateVariant(ctx, db.UpdateVariantParams{
		ID:       v.ID,
		Price:    v.Price,
		IsActive: v.IsActive,
	})
	if err != nil {
		return fmt.Errorf("update variant: %w", err)
	}

	return nil
}

// LockProductStatus returns the status of a product in any store. No other
// transaction can change the product until this one ends.
func (r *Repository) LockProductStatus(ctx context.Context, tx pgx.Tx, id uuid.UUID) (string, error) {
	status, err := r.queries.WithTx(tx).LockProductStatus(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrProductNotFound
	}
	if err != nil {
		return "", fmt.Errorf("lock product status: %w", err)
	}

	return status, nil
}

// SetProductBlock saves a new status and why the product is blocked, or nil when
// it no longer is.
func (r *Repository) SetProductBlock(
	ctx context.Context,
	tx pgx.Tx,
	id uuid.UUID,
	status string,
	reason *string,
) error {
	err := r.queries.WithTx(tx).SetProductBlock(ctx, db.SetProductBlockParams{
		ID:          id,
		Status:      status,
		BlockReason: reason,
	})
	if err != nil {
		return fmt.Errorf("set product block: %w", err)
	}

	return nil
}

// HasProducts reports whether the store has any product, in any status.
func (r *Repository) HasProducts(ctx context.Context, tx pgx.Tx, storeID uuid.UUID) (bool, error) {
	found, err := r.queries.WithTx(tx).HasProducts(ctx, storeID)
	if err != nil {
		return false, fmt.Errorf("find products of store: %w", err)
	}

	return found, nil
}

// InsertStock gives a new variant its first stock.
func (r *Repository) InsertStock(ctx context.Context, tx pgx.Tx, variantID uuid.UUID, quantity int32) error {
	err := r.queries.WithTx(tx).InsertStock(ctx, db.InsertStockParams{VariantID: variantID, Quantity: quantity})
	if err != nil {
		return fmt.Errorf("insert stock: %w", err)
	}

	return nil
}

// UpdateMinPrice must follow every change to the variants of a product, in the
// same transaction. The catalog filters and sorts by this price.
func (r *Repository) UpdateMinPrice(ctx context.Context, tx pgx.Tx, productID uuid.UUID) error {
	if err := r.queries.WithTx(tx).UpdateMinPrice(ctx, productID); err != nil {
		return fmt.Errorf("update lowest price: %w", err)
	}

	return nil
}

// SetImages replaces the images of a product. It returns ErrImageUsed when one
// belongs to another product.
func (r *Repository) SetImages(ctx context.Context, tx pgx.Tx, productID uuid.UUID, keys []string) error {
	q := r.queries.WithTx(tx)
	if err := q.DeleteImages(ctx, productID); err != nil {
		return fmt.Errorf("delete images: %w", err)
	}

	if err := q.InsertImages(ctx, db.InsertImagesParams{ProductID: productID, ObjectKeys: keys}); err != nil {
		return productError("insert images", err)
	}

	return nil
}

// addDetails fills in the variants and images.
func addDetails(ctx context.Context, q *db.Queries, products []Product) error {
	ids := make([]uuid.UUID, len(products))
	byID := make(map[uuid.UUID]*Product, len(products))
	for i := range products {
		ids[i] = products[i].ID
		byID[ids[i]] = &products[i]
	}

	variants, err := q.ListVariants(ctx, ids)
	if err != nil {
		return fmt.Errorf("list variants: %w", err)
	}

	for _, row := range variants {
		v, err := toVariant(row)
		if err != nil {
			return err
		}

		p := byID[row.ProductID]
		p.Variants = append(p.Variants, v)
	}

	images, err := q.ListImages(ctx, ids)
	if err != nil {
		return fmt.Errorf("list images: %w", err)
	}

	for _, row := range images {
		p := byID[row.ProductID]
		p.Images = append(p.Images, Image{Key: row.ObjectKey, Position: int(row.Position)})
	}

	return nil
}

func productError(action string, err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pgErr.ConstraintName {
		case "products_category_id_fkey":
			return ErrCategoryNotFound
		case "product_variants_sku_key":
			return ErrSKUTaken
		case "product_images_object_key_key":
			return ErrImageUsed
		}
	}

	return fmt.Errorf("%s: %w", action, err)
}

func toProduct(row db.LockProductRow) Product {
	return Product{
		ID:          row.ID,
		CategoryID:  row.CategoryID,
		Name:        row.Name,
		Slug:        row.Slug,
		Description: row.Description,
		Status:      row.Status,
		BlockReason: row.BlockReason,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}
}

func toVariant(row db.ProductVariant) (Variant, error) {
	v := Variant{
		ID:          row.ID,
		SKU:         row.Sku,
		Price:       row.Price,
		WeightGrams: int(row.WeightGrams),
		IsActive:    row.IsActive,
	}
	if err := json.Unmarshal(row.Attributes, &v.Attributes); err != nil {
		return Variant{}, fmt.Errorf("decode attributes of variant %s: %w", row.ID, err)
	}

	return v, nil
}
