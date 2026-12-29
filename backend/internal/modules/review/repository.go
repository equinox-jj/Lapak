package review

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

type Repository struct{ queries *db.Queries }

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{queries: db.New(pool)} }

// Insert returns ErrAlreadyReviewed when the item has a review.
func (r *Repository) Insert(ctx context.Context, userID, itemID, productID uuid.UUID, in Input) (Review, error) {
	params := db.InsertReviewParams{
		OrderItemID: itemID,
		UserID:      userID,
		ProductID:   productID,
		Rating:      int16(in.Rating), //nolint:gosec // the service allows 1 to 5
	}
	if in.Comment != "" {
		params.Comment = &in.Comment
	}

	row, err := r.queries.InsertReview(ctx, params)
	if errors.Is(err, pgx.ErrNoRows) {
		return Review{}, ErrAlreadyReviewed
	}
	if err != nil {
		return Review{}, fmt.Errorf("insert review: %w", err)
	}

	return toReview(row), nil
}

// SetReply returns ErrReviewNotFound for reviews of other stores too.
func (r *Repository) SetReply(ctx context.Context, storeID, id uuid.UUID, reply string) (Review, error) {
	row, err := r.queries.ReplyToReview(ctx, db.ReplyToReviewParams{Reply: reply, ID: id, StoreID: storeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Review{}, ErrReviewNotFound
	}
	if err != nil {
		return Review{}, fmt.Errorf("reply to review: %w", err)
	}

	return toReview(row), nil
}

// List returns the newest reviews first. beforeID is the last review of the
// previous page, or nil.
func (r *Repository) List(
	ctx context.Context,
	productID uuid.UUID,
	beforeID *uuid.UUID,
	limit int,
) ([]Published, error) {
	rows, err := r.queries.ListReviews(ctx, db.ListReviewsParams{
		ProductID: productID,
		BeforeID:  beforeID,
		MaxRows:   int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list reviews: %w", err)
	}

	list := make([]Published, len(rows))
	for i, row := range rows {
		list[i] = Published{Review: toReview(row.Review), AuthorName: row.FullName}
	}

	return list, nil
}

func toReview(row db.Review) Review {
	return Review{
		ID:          row.ID,
		Rating:      int(row.Rating),
		Comment:     row.Comment,
		SellerReply: row.SellerReply,
		CreatedAt:   row.CreatedAt,
	}
}
