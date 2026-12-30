package catalog

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/money"
	"github.com/equinox-jj/Lapak/backend/internal/slug"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const (
	maxProductNameLen        = 120
	maxProductDescriptionLen = 5000
	maxVariants              = 100 // of one product
	maxSKULen                = 64
	maxAttributes            = 10
	maxAttributeLen          = 50
	maxPrice                 = 1_000_000_000_000 // leaves room for order totals
	maxWeightGrams           = 1_000_000
	maxLowStockThreshold     = 1_000_000
)

// StoreProducts returns one page of a store's products and whether there are
// more.
func (s *Service) StoreProducts(
	ctx context.Context,
	storeID uuid.UUID,
	f ProductFilter,
	limit int,
) ([]Product, bool, error) {
	products, err := s.repo.StoreProducts(ctx, storeID, f, limit+1)
	if err != nil {
		return nil, false, err
	}

	if len(products) > limit {
		return products[:limit], true, nil
	}

	return products, false, nil
}

// CreateProduct adds a draft with its variants.
func (s *Service) CreateProduct(ctx context.Context, storeID uuid.UUID, in ProductInput) (Product, error) {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)

	var v validate.Fields
	v.Text("name", in.Name, maxProductNameLen)
	v.OptionalMultilineText("description", in.Description, maxProductDescriptionLen)
	checkCategoryID(&v, in.CategoryID)

	var variants []Variant
	if len(in.Variants) > maxVariants {
		v.Add(apperr.Field{
			Name:    "variants",
			Code:    "TOO_MANY",
			Message: "Must have at most " + strconv.Itoa(maxVariants) + " variants.",
		})
	} else {
		variants = make([]Variant, len(in.Variants))
		for i, variant := range in.Variants {
			variants[i] = checkVariant(&v, "variants["+strconv.Itoa(i)+"].", variant)
		}
	}

	if err := v.Err(); err != nil {
		return Product{}, err
	}

	var created Product
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := s.insertProduct(ctx, tx, storeID, Product{
			CategoryID:  in.CategoryID,
			Name:        in.Name,
			Slug:        productSlug(in.Name),
			Description: in.Description,
		})
		if err != nil {
			return err
		}

		for _, variant := range variants {
			if _, err := s.insertVariant(ctx, tx, p.ID, variant); err != nil {
				return err
			}
		}

		if err := s.repo.UpdateMinPrice(ctx, tx, p.ID); err != nil {
			return err
		}

		// Read back, so that the variants have their usual order.
		created, err = s.repo.LockProduct(ctx, tx, storeID, p.ID)
		return err
	})
	if err != nil {
		return Product{}, err
	}

	return created, nil
}

// UpdateProduct changes a product, and publishes, unpublishes or archives it.
func (s *Service) UpdateProduct(ctx context.Context, storeID, id uuid.UUID, in ProductChanges) (Product, error) {
	var v validate.Fields
	if in.Name != nil {
		in.Name = new(strings.TrimSpace(*in.Name))
		v.Text("name", *in.Name, maxProductNameLen)
	}
	if in.Description != nil {
		in.Description = new(strings.TrimSpace(*in.Description))
		v.OptionalMultilineText("description", *in.Description, maxProductDescriptionLen)
	}
	if in.CategoryID != nil {
		checkCategoryID(&v, *in.CategoryID)
	}
	if in.Status != nil && !slices.Contains([]string{statusDraft, statusActive, statusArchived}, *in.Status) {
		v.Add(apperr.Field{
			Name:    "status",
			Code:    "INVALID_FORMAT",
			Message: "Must be draft, active or archived.",
		})
	}

	if err := v.Err(); err != nil {
		return Product{}, err
	}

	var updated Product
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := s.repo.LockProduct(ctx, tx, storeID, id)
		if err != nil {
			return err
		}

		if in.Status != nil && *in.Status != p.Status {
			if err := s.checkStatusChange(ctx, storeID, p, *in.Status); err != nil {
				return err
			}

			p.Status = *in.Status
		}

		if in.Name != nil {
			p.Name = *in.Name
		}

		if in.Description != nil {
			p.Description = *in.Description
		}

		if in.CategoryID != nil {
			p.CategoryID = *in.CategoryID
		}

		updated, err = s.repo.UpdateProduct(ctx, tx, p)
		return err
	})
	if err != nil {
		return Product{}, err
	}

	return updated, nil
}

func (s *Service) CreateVariant(ctx context.Context, storeID, productID uuid.UUID, in VariantInput) (Variant, error) {
	var v validate.Fields
	variant := checkVariant(&v, "", in)
	if err := v.Err(); err != nil {
		return Variant{}, err
	}

	var created Variant
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := s.repo.LockProduct(ctx, tx, storeID, productID)
		if err != nil {
			return err
		}

		if len(p.Variants) >= maxVariants {
			return ErrTooManyVariants
		}

		created, err = s.insertVariant(ctx, tx, productID, variant)
		if err != nil {
			return err
		}

		return s.repo.UpdateMinPrice(ctx, tx, productID)
	})
	if err != nil {
		return Variant{}, err
	}

	return created, nil
}

func (s *Service) UpdateVariant(ctx context.Context, storeID, id uuid.UUID, in VariantChanges) (Variant, error) {
	var (
		v     validate.Fields
		price int64
	)

	if in.Price != nil {
		price = checkPrice(&v, "price", *in.Price)
	}
	if t := in.LowStockThreshold; t != nil && (*t < 0 || *t > maxLowStockThreshold) {
		v.Add(apperr.Field{
			Name:    "lowStockThreshold",
			Code:    "OUT_OF_RANGE",
			Message: "Must be from 0 to " + strconv.Itoa(maxLowStockThreshold) + ".",
		})
	}
	if err := v.Err(); err != nil {
		return Variant{}, err
	}

	var updated Variant
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		productID, err := s.repo.VariantProduct(ctx, tx, storeID, id)
		if err != nil {
			return err
		}

		// Publishing and changes to other variants must wait, or the product
		// could end up without an active variant.
		p, err := s.repo.LockProduct(ctx, tx, storeID, productID)
		if err != nil {
			return err
		}

		i := slices.IndexFunc(p.Variants, func(v Variant) bool { return v.ID == id })
		if i < 0 {
			return ErrVariantNotFound
		}

		variant := &p.Variants[i]
		if in.Price != nil {
			variant.Price = price
		}

		if in.IsActive != nil {
			variant.IsActive = *in.IsActive
		}

		if p.Status == statusActive && !hasActiveVariant(p) {
			return ErrLastVariant
		}

		if in.LowStockThreshold != nil {
			variant.LowStockThreshold = *in.LowStockThreshold
			if err := s.stock.SetLowStockThreshold(ctx, tx, id, variant.LowStockThreshold); err != nil {
				return err
			}
		}

		updated = *variant
		if err := s.repo.UpdateVariant(ctx, tx, updated); err != nil {
			return err
		}

		return s.repo.UpdateMinPrice(ctx, tx, productID)
	})
	if err != nil {
		return Variant{}, err
	}

	return updated, nil
}

// checkStatusChange decides whether the seller may give the product a new status
// (BR-CAT-2, BR-CAT-4, BR-CAT-7).
func (s *Service) checkStatusChange(ctx context.Context, storeID uuid.UUID, p Product, status string) error {
	if p.Status == statusBlocked {
		return ErrProductBlocked
	}

	if status != statusActive {
		return nil
	}

	approved, err := s.stores.IsApproved(ctx, storeID)
	if err != nil {
		return err
	}

	if !approved {
		return ErrStoreNotApproved
	}

	var v validate.Fields
	if !hasActiveVariant(p) {
		v.Add(apperr.Field{Name: "variants", Code: "REQUIRED", Message: "Add an active variant before publishing."})
	}
	if len(p.Images) == 0 {
		v.Add(apperr.Field{Name: "images", Code: "REQUIRED", Message: "Add an image before publishing."})
	}

	return v.Err()
}

// insertProduct adds random characters to a slug that is taken, because
// different products may have the same name.
func (s *Service) insertProduct(ctx context.Context, tx pgx.Tx, storeID uuid.UUID, p Product) (Product, error) {
	created, inserted, err := s.repo.InsertProduct(ctx, tx, storeID, p)
	if err != nil || inserted {
		return created, err
	}

	p.Slug += "-" + randomSuffix()
	created, inserted, err = s.repo.InsertProduct(ctx, tx, storeID, p)
	if err == nil && !inserted {
		err = fmt.Errorf("product slug %s is taken", p.Slug)
	}

	return created, err
}

// insertVariant adds a variant without any units in stock.
func (s *Service) insertVariant(ctx context.Context, tx pgx.Tx, productID uuid.UUID, v Variant) (Variant, error) {
	created, err := s.repo.InsertVariant(ctx, tx, productID, v)
	if err != nil {
		return Variant{}, err
	}

	created.LowStockThreshold, err = s.stock.Open(ctx, tx, created.ID)
	return created, err
}

// productSlug adds random characters to names without Latin letters, and to
// "suggest", which is a route next to /v1/products/{slug}.
func productSlug(name string) string {
	switch s := slug.Make(name); s {
	case "":
		return "product-" + randomSuffix()
	case "suggest":
		return s + "-" + randomSuffix()
	default:
		return s
	}
}

func hasActiveVariant(p Product) bool {
	return slices.ContainsFunc(p.Variants, func(v Variant) bool { return v.IsActive })
}

func checkCategoryID(v *validate.Fields, id uuid.UUID) {
	if id == uuid.Nil {
		v.Add(apperr.Field{Name: "categoryId", Code: "REQUIRED", Message: "This field is required."})
	}
}

// checkVariant returns the cleaned variant. The prefix goes before field names.
func checkVariant(v *validate.Fields, prefix string, in VariantInput) Variant {
	out := Variant{
		SKU:         strings.TrimSpace(in.SKU),
		Attributes:  make(map[string]string, len(in.Attributes)),
		WeightGrams: in.WeightGrams,
	}

	v.Text(prefix+"sku", out.SKU, maxSKULen)
	out.Price = checkPrice(v, prefix+"price", in.Price)
	if in.WeightGrams < 1 || in.WeightGrams > maxWeightGrams {
		v.Add(apperr.Field{
			Name:    prefix + "weightGrams",
			Code:    "OUT_OF_RANGE",
			Message: "Must be from 1 to " + strconv.Itoa(maxWeightGrams) + ".",
		})
	}

	if !cleanAttributes(in.Attributes, out.Attributes) {
		v.Add(apperr.Field{
			Name: prefix + "attributes",
			Code: "INVALID_FORMAT",
			Message: fmt.Sprintf("Must be at most %d different names with values, each of 1 to %d characters.",
				maxAttributes, maxAttributeLen),
		})
	}

	return out
}

// cleanAttributes copies trimmed names and values, and reports whether they are
// valid.
func cleanAttributes(in, out map[string]string) bool {
	if len(in) > maxAttributes {
		return false
	}

	var v validate.Fields
	for name, value := range in {
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		v.Text("name", name, maxAttributeLen)
		v.Text("value", value, maxAttributeLen)
		out[name] = value
	}

	return v.Err() == nil && len(out) == len(in)
}

// checkPrice returns whole rupiah (BR-CAT-5).
func checkPrice(v *validate.Fields, name string, m Money) int64 {
	if m == (Money{}) {
		v.Add(apperr.Field{Name: name, Code: "REQUIRED", Message: "This field is required."})
		return 0
	}

	if m.Currency != money.Currency {
		v.Add(apperr.Field{
			Name:    name + ".currency",
			Code:    "INVALID_FORMAT",
			Message: "Must be " + money.Currency + ".",
		})
	}

	amount, err := strconv.ParseUint(m.Amount, 10, 63) // refuses signs, spaces and decimals
	if err != nil || amount > maxPrice {
		v.Add(apperr.Field{
			Name:    name + ".amount",
			Code:    "INVALID_FORMAT",
			Message: "Must be a whole number from 0 to " + strconv.Itoa(maxPrice) + ".",
		})
		return 0
	}

	return int64(amount)
}
