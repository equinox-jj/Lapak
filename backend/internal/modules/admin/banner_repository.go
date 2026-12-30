package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

// ActiveBanners returns at most maxRows banners to show now, by position.
func (r *Repository) ActiveBanners(ctx context.Context, maxRows int) ([]Banner, error) {
	rows, err := r.queries.ListActiveBanners(ctx, int64(maxRows))
	if err != nil {
		return nil, fmt.Errorf("list active banners: %w", err)
	}

	return toBanners(rows), nil
}

func (r *Repository) Banners(ctx context.Context, afterID *uuid.UUID, maxRows int) ([]Banner, error) {
	rows, err := r.queries.ListBanners(ctx, db.ListBannersParams{AfterID: afterID, MaxRows: int64(maxRows)})
	if err != nil {
		return nil, fmt.Errorf("list banners: %w", err)
	}

	return toBanners(rows), nil
}

func (r *Repository) InsertBanner(ctx context.Context, tx pgx.Tx, in BannerInput) (Banner, error) {
	params := db.InsertBannerParams{
		ImageUrl: in.ImageURL,
		Position: int32(in.Position), //nolint:gosec // the service checks the range
		StartsAt: in.StartsAt,
		EndsAt:   in.EndsAt,
	}
	if in.LinkURL != "" {
		params.LinkUrl = &in.LinkURL
	}

	row, err := r.queries.WithTx(tx).InsertBanner(ctx, params)
	if err != nil {
		return Banner{}, fmt.Errorf("insert banner: %w", err)
	}

	return toBanner(row), nil
}

// DeleteBanner returns what it deleted, or ErrBannerNotFound.
func (r *Repository) DeleteBanner(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Banner, error) {
	row, err := r.queries.WithTx(tx).DeleteBanner(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Banner{}, ErrBannerNotFound
	}
	if err != nil {
		return Banner{}, fmt.Errorf("delete banner: %w", err)
	}

	return toBanner(row), nil
}

func toBanners(rows []db.Banner) []Banner {
	banners := make([]Banner, len(rows))
	for i, row := range rows {
		banners[i] = toBanner(row)
	}

	return banners
}

func toBanner(row db.Banner) Banner {
	b := Banner{
		ID:       row.ID,
		ImageURL: row.ImageUrl,
		Position: int(row.Position),
		StartsAt: row.StartsAt,
		EndsAt:   row.EndsAt,
	}
	if row.LinkUrl != nil {
		b.LinkURL = *row.LinkUrl
	}

	return b
}
