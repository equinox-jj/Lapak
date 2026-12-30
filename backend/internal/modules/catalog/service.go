package catalog

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/platform/audit"
	"github.com/equinox-jj/Lapak/backend/internal/platform/storage"
	"github.com/equinox-jj/Lapak/backend/internal/slug"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const maxCategoryNameLen = 60

type (
	// Stores is the part of the store module that the catalog needs.
	Stores interface {
		IsApproved(ctx context.Context, id uuid.UUID) (bool, error)
	}

	// Stock is the part of the inventory module that the catalog needs.
	Stock interface {
		// Open must follow the insert of every variant. It returns the low-stock
		// threshold.
		Open(ctx context.Context, tx pgx.Tx, variantID uuid.UUID) (int, error)
		Restock(ctx context.Context, tx pgx.Tx, variantID uuid.UUID, quantity int) error
		SetLowStockThreshold(ctx context.Context, tx pgx.Tx, variantID uuid.UUID, threshold int) error
	}

	Service struct {
		pool   *pgxpool.Pool
		repo   *Repository
		stores Stores
		stock  Stock
		files  *storage.Storage
	}
)

func NewService(
	pool *pgxpool.Pool,
	repo *Repository,
	stores Stores,
	stock Stock,
	files *storage.Storage,
) *Service {
	return &Service{pool: pool, repo: repo, stores: stores, stock: stock, files: files}
}

// Categories returns every category by name, not yet as a tree.
func (s *Service) Categories(ctx context.Context) ([]Category, error) {
	return s.repo.Categories(ctx)
}

// CreateCategory adds a category below parentID, or at the top level for nil.
func (s *Service) CreateCategory(
	ctx context.Context,
	actorID uuid.UUID,
	name string,
	parentID *uuid.UUID,
) (Category, error) {
	name = strings.TrimSpace(name)

	var v validate.Fields
	v.Text("name", name, maxCategoryNameLen)
	if err := v.Err(); err != nil {
		return Category{}, err
	}

	var created Category
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		all, err := s.repo.LockCategories(ctx, tx)
		if err != nil {
			return err
		}

		parentSlug := ""
		if parentID != nil {
			parent, found := findCategory(all, *parentID)
			if !found {
				return ErrCategoryNotFound
			}

			parentSlug = parent.Slug
		}

		created, err = s.insertCategory(ctx, tx, Category{
			ParentID: parentID,
			Name:     name,
			Slug:     categorySlug(parentSlug, name),
		})
		if err != nil {
			return err
		}

		return audit.Write(ctx, tx, categoryEntry("category.create", actorID, nil, &created))
	})
	if err != nil {
		return Category{}, err
	}

	return created, nil
}

// UpdateCategory renames or moves a category, along with everything below it.
func (s *Service) UpdateCategory(ctx context.Context, actorID, id uuid.UUID, in CategoryChanges) (Category, error) {
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)

		var v validate.Fields
		v.Text("name", name, maxCategoryNameLen)
		if err := v.Err(); err != nil {
			return Category{}, err
		}

		in.Name = &name
	}

	var after Category
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		all, err := s.repo.LockCategories(ctx, tx)
		if err != nil {
			return err
		}

		before, found := findCategory(all, id)
		if !found {
			return ErrCategoryNotFound
		}

		after = before
		if in.Name != nil {
			after.Name = *in.Name
		}

		if in.Parent != nil {
			if err := checkMove(all, id, in.Parent.ID); err != nil {
				return err
			}

			after.ParentID = in.Parent.ID
		}

		if err := s.repo.UpdateCategory(ctx, tx, after); err != nil {
			return err
		}

		return audit.Write(ctx, tx, categoryEntry("category.update", actorID, &before, &after))
	})
	if err != nil {
		return Category{}, err
	}

	return after, nil
}

// DeleteCategory refuses categories with subcategories or products.
func (s *Service) DeleteCategory(ctx context.Context, actorID, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		all, err := s.repo.LockCategories(ctx, tx)
		if err != nil {
			return err
		}

		category, found := findCategory(all, id)
		if !found {
			return ErrCategoryNotFound
		}

		if slices.ContainsFunc(all, func(c Category) bool { return c.ParentID != nil && *c.ParentID == id }) {
			return ErrCategoryHasChildren
		}

		if err := s.repo.DeleteCategory(ctx, tx, id); err != nil {
			return err
		}

		return audit.Write(ctx, tx, categoryEntry("category.delete", actorID, &category, nil))
	})
}

// insertCategory adds random characters to a slug that is taken. A category that
// was renamed or moved keeps its slug, so a new one can want the same.
func (s *Service) insertCategory(ctx context.Context, tx pgx.Tx, c Category) (Category, error) {
	created, inserted, err := s.repo.InsertCategory(ctx, tx, c)
	if err != nil || inserted {
		return created, err
	}

	c.Slug += "-" + randomSuffix()
	created, inserted, err = s.repo.InsertCategory(ctx, tx, c)
	if err == nil && !inserted {
		err = fmt.Errorf("category slug %s is taken", c.Slug)
	}

	return created, err
}

// checkMove refuses a parent that does not exist, or that is the category itself
// or below it.
func checkMove(all []Category, id uuid.UUID, parentID *uuid.UUID) error {
	for next := parentID; next != nil; {
		if *next == id {
			return apperr.Validation(apperr.Field{
				Name:    "parentId",
				Code:    "NOT_ALLOWED",
				Message: "A category cannot be inside itself.",
			})
		}

		parent, found := findCategory(all, *next)
		if !found {
			return ErrCategoryNotFound
		}

		next = parent.ParentID
	}

	return nil
}

func findCategory(all []Category, id uuid.UUID) (Category, bool) {
	i := slices.IndexFunc(all, func(c Category) bool { return c.ID == id })
	if i < 0 {
		return Category{}, false
	}

	return all[i], true
}

// categorySlug starts with the parent's slug, because names such as "Shoes"
// appear in several places. Names without Latin letters get random characters.
func categorySlug(parentSlug, name string) string {
	s := slug.Make(name)
	if s == "" {
		s = "category-" + randomSuffix()
	}

	if parentSlug == "" {
		return s
	}

	return parentSlug + "-" + s
}

func randomSuffix() string { return uuid.NewString()[:8] }

// categoryEntry describes a change. A nil category did not or does not exist.
func categoryEntry(action string, actorID uuid.UUID, before, after *Category) audit.Entry {
	entry := audit.Entry{ActorID: &actorID, Action: action, EntityType: "category"}
	if before != nil {
		entry.EntityID = before.ID.String()
		entry.Before = auditedCategory(*before)
	}

	if after != nil {
		entry.EntityID = after.ID.String()
		entry.After = auditedCategory(*after)
	}

	return entry
}

func auditedCategory(c Category) map[string]any {
	changes := map[string]any{"name": c.Name, "slug": c.Slug}
	if c.ParentID != nil {
		changes["parentId"] = c.ParentID
	}

	return changes
}
