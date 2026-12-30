package admin

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/platform/audit"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const (
	maxURLLen        = 500
	maxPosition      = 1000
	maxActiveBanners = 100
)

var ErrBannerNotFound = apperr.New("BANNER_NOT_FOUND", "This banner does not exist.")

type (
	Banner struct {
		ID uuid.UUID
		BannerInput
	}

	BannerInput struct {
		ImageURL string
		LinkURL  string // may be empty
		Position int    // lower ones come first
		StartsAt *time.Time
		EndsAt   *time.Time
	}
)

func (s *Service) ActiveBanners(ctx context.Context) ([]Banner, error) {
	return s.repo.ActiveBanners(ctx, maxActiveBanners)
}

// Banners returns one page of all banners and whether there are more. afterID is
// the last banner of the previous page, or nil.
func (s *Service) Banners(ctx context.Context, afterID *uuid.UUID, limit int) ([]Banner, bool, error) {
	banners, err := s.repo.Banners(ctx, afterID, limit+1)
	if err != nil {
		return nil, false, err
	}

	if len(banners) > limit {
		return banners[:limit], true, nil
	}

	return banners, false, nil
}

func (s *Service) CreateBanner(ctx context.Context, actorID uuid.UUID, in BannerInput) (Banner, error) {
	in.ImageURL, in.LinkURL = strings.TrimSpace(in.ImageURL), strings.TrimSpace(in.LinkURL)
	if err := in.check(time.Now()); err != nil {
		return Banner{}, err
	}

	var b Banner
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if b, err = s.repo.InsertBanner(ctx, tx, in); err != nil {
			return err
		}

		return audit.Write(ctx, tx, audit.Entry{
			ActorID:    &actorID,
			Action:     "banner.create",
			EntityType: "banner",
			EntityID:   b.ID.String(),
			After:      bannerFields(b),
		})
	})
	if err != nil {
		return Banner{}, err
	}

	return b, nil
}

func (s *Service) DeleteBanner(ctx context.Context, actorID, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		b, err := s.repo.DeleteBanner(ctx, tx, id)
		if err != nil {
			return err
		}

		return audit.Write(ctx, tx, audit.Entry{
			ActorID:    &actorID,
			Action:     "banner.delete",
			EntityType: "banner",
			EntityID:   id.String(),
			Before:     bannerFields(b),
		})
	})
}

func (in BannerInput) check(now time.Time) error {
	var v validate.Fields
	if in.ImageURL == "" {
		v.Add(apperr.Field{Name: "imageUrl", Code: "REQUIRED", Message: "This field is required."})
	}

	v.OptionalURL("imageUrl", in.ImageURL, maxURLLen)
	v.OptionalURL("linkUrl", in.LinkURL, maxURLLen)
	if in.Position < 0 || in.Position > maxPosition {
		v.Add(apperr.Field{Name: "position", Code: "OUT_OF_RANGE", Message: "Must be from 0 to 1000."})
	}

	if in.EndsAt != nil {
		if in.StartsAt != nil && !in.EndsAt.After(*in.StartsAt) {
			v.Add(apperr.Field{Name: "endsAt", Code: "OUT_OF_RANGE", Message: "Must be after the start."})
		} else if !in.EndsAt.After(now) {
			v.Add(apperr.Field{Name: "endsAt", Code: "OUT_OF_RANGE", Message: "Must be in the future."})
		}
	}

	return v.Err()
}

func bannerFields(b Banner) map[string]any {
	fields := map[string]any{"imageUrl": b.ImageURL, "position": b.Position}
	if b.LinkURL != "" {
		fields["linkUrl"] = b.LinkURL
	}

	if b.StartsAt != nil {
		fields["startsAt"] = *b.StartsAt
	}

	if b.EndsAt != nil {
		fields["endsAt"] = *b.EndsAt
	}

	return fields
}
