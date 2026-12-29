package catalog

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"
)

const (
	demoProducts = 1000
	demoUploads  = 16 // at once
)

// demoProduct is one product before it is saved.
type demoProduct struct {
	item     demoItem
	name     string
	color    demoColor
	variants []Variant
	stock    []int32 // of each variant
	imageKey string
}

// SeedDemoProducts fills the store with published products, unless it has any.
func (s *Service) SeedDemoProducts(ctx context.Context, storeID uuid.UUID) error {
	var found bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		found, err = s.repo.HasProducts(ctx, tx, storeID)
		return err
	})
	if err != nil {
		return err
	}

	products := makeDemoProducts(storeID)
	if !found {
		if err := s.uploadDemoImages(ctx, products); err != nil {
			return err
		}

		if found, err = s.insertDemoProducts(ctx, storeID, products); err != nil {
			return err
		}
	}

	if found {
		slog.InfoContext(ctx, "the demo store already has products", "storeId", storeID)
		return nil
	}

	slog.InfoContext(ctx, "demo products created", "storeId", storeID, "count", len(products))
	return nil
}

// insertDemoProducts adds all or nothing, so that a failed run can simply be
// repeated. It reports true when another run was first.
func (s *Service) insertDemoProducts(ctx context.Context, storeID uuid.UUID, products []demoProduct) (bool, error) {
	var found bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		categories, err := s.demoCategories(ctx, tx)
		if err != nil {
			return err
		}

		// Only now, because runs take turns once they lock the categories.
		if found, err = s.repo.HasProducts(ctx, tx, storeID); err != nil || found {
			return err
		}

		for _, p := range products {
			if err := s.insertDemoProduct(ctx, tx, storeID, categories[p.item.category], p); err != nil {
				return fmt.Errorf("add %s: %w", p.name, err)
			}
		}

		return nil
	})

	return found, err
}

// uploadDemoImages stores one image per product. The keys are the same on every
// run, so repeating a failed one leaves no unused files.
func (s *Service) uploadDemoImages(ctx context.Context, products []demoProduct) error {
	type picture struct{ item, color string }
	pictures := map[picture][]byte{}

	uploads, ctx := errgroup.WithContext(ctx)
	uploads.SetLimit(demoUploads)
	for _, p := range products {
		id := picture{p.item.name, p.color.name}
		if pictures[id] == nil {
			file, err := drawPNG(p.item.drawing, p.color.value)
			if err != nil {
				return err
			}

			pictures[id] = file
		}

		file := pictures[id]
		uploads.Go(func() error { return s.files.Put(ctx, p.imageKey, "image/png", file) })
	}

	return uploads.Wait()
}

// demoCategories returns the category of every item by name, and adds the ones
// that are missing.
func (s *Service) demoCategories(ctx context.Context, tx pgx.Tx) (map[string]uuid.UUID, error) {
	all, err := s.repo.LockCategories(ctx, tx)
	if err != nil {
		return nil, err
	}

	ensure := func(parent Category, name string) (Category, error) {
		var parentID *uuid.UUID
		if parent.ID != uuid.Nil {
			parentID = &parent.ID
		}

		for _, c := range all {
			sameParent := (c.ParentID == nil && parentID == nil) ||
				(c.ParentID != nil && parentID != nil && *c.ParentID == *parentID)
			if sameParent && strings.EqualFold(c.Name, name) {
				return c, nil
			}
		}

		c, err := s.insertCategory(ctx, tx, Category{
			ParentID: parentID,
			Name:     name,
			Slug:     categorySlug(parent.Slug, name),
		})
		all = append(all, c)
		return c, err
	}

	ids := map[string]uuid.UUID{}
	for _, item := range demoItems {
		group, err := ensure(Category{}, item.group)
		if err != nil {
			return nil, err
		}

		category, err := ensure(group, item.category)
		if err != nil {
			return nil, err
		}

		ids[item.category] = category.ID
	}

	return ids, nil
}

func (s *Service) insertDemoProduct(
	ctx context.Context,
	tx pgx.Tx,
	storeID, categoryID uuid.UUID,
	in demoProduct,
) error {
	p, err := s.insertProduct(ctx, tx, storeID, Product{
		CategoryID: categoryID,
		Name:       in.name,
		Slug:       productSlug(in.name),
		Description: fmt.Sprintf("%s\n\nColour: %s. A sample product: it cannot really be delivered.",
			in.item.description, in.color.name),
	})
	if err != nil {
		return err
	}

	for i, v := range in.variants {
		variant, err := s.repo.InsertVariant(ctx, tx, p.ID, v)
		if err != nil {
			return err
		}

		if err := s.repo.InsertStock(ctx, tx, variant.ID, in.stock[i]); err != nil {
			return err
		}
	}

	if err := s.repo.UpdateMinPrice(ctx, tx, p.ID); err != nil {
		return err
	}

	if err := s.repo.SetImages(ctx, tx, p.ID, []string{in.imageKey}); err != nil {
		return err
	}

	p.Status = statusActive
	_, err = s.repo.UpdateProduct(ctx, tx, p)
	return err
}

// makeDemoProducts returns the same products on every run. It goes through all
// items before it repeats one.
func makeDemoProducts(storeID uuid.UUID) []demoProduct {
	products := make([]demoProduct, demoProducts)
	for n := range products {
		index, round := n%len(demoItems), n/len(demoItems)
		item := demoItems[index]
		style, material := round%len(demoStyles), round/len(demoStyles)%len(item.materials)

		p := demoProduct{
			item:     item,
			name:     demoStyles[style] + " " + item.materials[material] + " " + item.name,
			color:    demoColors[(index+round)%len(demoColors)],
			imageKey: imagePrefix(storeID) + uuid.NewSHA1(storeID, fmt.Appendf(nil, "demo %d", n)).String() + ".png",
		}

		// Steps of 5% of the item's price, in whole thousands.
		price := item.price * int64(100+5*(style+2*material)) / 100 / 1000 * 1000
		add := func(suffix string, attributes map[string]string, price int64) {
			stock := int32((n*7 + len(p.variants)*5) % 13) //nolint:gosec // below 13
			if n%25 == 0 {
				stock = 0 // the whole product is sold out
			}

			p.stock = append(p.stock, stock)
			p.variants = append(p.variants, Variant{
				SKU:         fmt.Sprintf("DEMO-%04d-%s", n+1, suffix),
				Attributes:  attributes,
				Price:       price,
				WeightGrams: item.weight,
			})
		}

		if len(item.sizes) == 0 {
			add("1", map[string]string{"color": p.color.name}, price)
		}

		for i, size := range item.sizes {
			attributes := map[string]string{"color": p.color.name, "size": size}
			add(strings.ReplaceAll(size, " ", ""), attributes, price+int64(i)*item.sizeStep)
		}

		products[n] = p
	}

	return products
}
