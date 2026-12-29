package catalog

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

type Repository struct {
	queries *db.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{queries: db.New(pool)}
}

// Categories returns every category by name.
func (r *Repository) Categories(ctx context.Context) ([]Category, error) {
	return listCategories(ctx, r.queries)
}

// LockCategories returns every category and lets no other transaction change
// one until this one ends.
func (r *Repository) LockCategories(ctx context.Context, tx pgx.Tx) ([]Category, error) {
	q := r.queries.WithTx(tx)
	if err := q.LockCategories(ctx); err != nil {
		return nil, fmt.Errorf("lock categories: %w", err)
	}

	return listCategories(ctx, q)
}

// InsertCategory reports false when the slug is taken, and returns
// ErrCategoryNameTaken when the name is.
func (r *Repository) InsertCategory(ctx context.Context, tx pgx.Tx, c Category) (Category, bool, error) {
	row, err := r.queries.WithTx(tx).InsertCategory(ctx, db.InsertCategoryParams{
		ParentID: c.ParentID,
		Name:     c.Name,
		Slug:     c.Slug,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Category{}, false, nil
	}
	if err != nil {
		return Category{}, false, categoryError("insert category", err)
	}

	return Category(row), true, nil
}

// UpdateCategory saves the name and parent. It returns ErrCategoryNameTaken when
// the name is taken there.
func (r *Repository) UpdateCategory(ctx context.Context, tx pgx.Tx, c Category) error {
	err := r.queries.WithTx(tx).UpdateCategory(ctx, db.UpdateCategoryParams{
		ID:       c.ID,
		ParentID: c.ParentID,
		Name:     c.Name,
	})
	if err != nil {
		return categoryError("update category", err)
	}

	return nil
}

// DeleteCategory returns ErrCategoryHasProducts when it is in use.
func (r *Repository) DeleteCategory(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if err := r.queries.WithTx(tx).DeleteCategory(ctx, id); err != nil {
		return categoryError("delete category", err)
	}

	return nil
}

func listCategories(ctx context.Context, q *db.Queries) ([]Category, error) {
	rows, err := q.ListCategories(ctx)
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}

	categories := make([]Category, len(rows))
	for i, row := range rows {
		categories[i] = Category(row)
	}

	return categories, nil
}

func categoryError(action string, err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pgErr.ConstraintName {
		case "categories_parent_id_name_key":
			return ErrCategoryNameTaken
		case "products_category_id_fkey":
			return ErrCategoryHasProducts
		}
	}

	return fmt.Errorf("%s: %w", action, err)
}
