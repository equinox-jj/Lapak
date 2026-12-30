package catalog

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const (
	maxImages      = 10      // of one product
	maxImageSize   = 5 << 20 // NFR-SEC-5
	uploadLifetime = 15 * time.Minute
)

// imageExtensions are the types that sellers may upload (NFR-SEC-5).
var imageExtensions = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
}

// CreateUpload lets the client send one image straight to storage.
func (s *Service) CreateUpload(ctx context.Context, storeID uuid.UUID, contentType string, size int) (Upload, error) {
	var v validate.Fields
	extension, ok := imageExtensions[contentType]
	if !ok {
		v.Add(apperr.Field{
			Name:    "contentType",
			Code:    "INVALID_FORMAT",
			Message: "Must be image/jpeg, image/png or image/webp.",
		})
	}
	if size < 1 || size > maxImageSize {
		v.Add(apperr.Field{
			Name:    "size",
			Code:    "OUT_OF_RANGE",
			Message: "Must be from 1 to " + strconv.Itoa(maxImageSize) + " bytes.",
		})
	}

	if err := v.Err(); err != nil {
		return Upload{}, err
	}

	key := imagePrefix(storeID) + uuid.NewString() + extension
	expiresAt := time.Now().Add(uploadLifetime)
	url, headers, err := s.files.SignUpload(ctx, key, contentType, int64(size), uploadLifetime)
	if err != nil {
		return Upload{}, err
	}

	return Upload{Key: key, URL: url, Headers: headers, ExpiresAt: expiresAt}, nil
}

// SetProductImages replaces the images of a product with these uploads.
func (s *Service) SetProductImages(ctx context.Context, storeID, id uuid.UUID, keys []string) (Product, error) {
	// Before the transaction, which must not wait for storage. A file cannot
	// change after this, because an upload never replaces one.
	if err := s.checkImages(ctx, storeID, keys); err != nil {
		return Product{}, err
	}

	var updated Product
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := s.repo.LockProduct(ctx, tx, storeID, id)
		if err != nil {
			return err
		}

		if p.Status == statusActive && len(keys) == 0 {
			return ErrLastImage
		}

		if err := s.repo.SetImages(ctx, tx, id, keys); err != nil {
			return err
		}

		p.Images = make([]Image, len(keys))
		for i, key := range keys {
			p.Images[i] = Image{Key: key, Position: i}
		}

		updated = p
		return nil
	})
	if err != nil {
		return Product{}, err
	}

	return updated, nil
}

// checkImages refuses keys that are not images uploaded by the store.
func (s *Service) checkImages(ctx context.Context, storeID uuid.UUID, keys []string) error {
	var v validate.Fields
	switch {
	case keys == nil: // left out, which must not mean "remove them all"
		v.Add(apperr.Field{Name: "keys", Code: "REQUIRED", Message: "This field is required."})
	case len(keys) > maxImages:
		v.Add(apperr.Field{
			Name:    "keys",
			Code:    "TOO_MANY",
			Message: "Must have at most " + strconv.Itoa(maxImages) + " images.",
		})
	}
	if err := v.Err(); err != nil {
		return err
	}

	for i, key := range keys {
		name := "keys[" + strconv.Itoa(i) + "]"
		if slices.Contains(keys[:i], key) {
			v.Add(apperr.Field{Name: name, Code: "DUPLICATE", Message: "This image is already in the list."})
			continue
		}

		found, valid := false, false
		if isImageKey(storeID, key) {
			var (
				contentType string
				err         error
			)

			if contentType, found, err = s.files.DetectType(ctx, key); err != nil {
				return err
			}

			extension, known := imageExtensions[contentType]
			valid = known && strings.HasSuffix(key, extension)
		}

		switch {
		case !found:
			v.Add(apperr.Field{Name: name, Code: "NOT_UPLOADED", Message: "This store has not uploaded this image."})
		case !valid:
			v.Add(apperr.Field{
				Name:    name,
				Code:    "INVALID_IMAGE",
				Message: "The file is not an image of the type it was uploaded as.",
			})
		}
	}

	return v.Err()
}

func imagePrefix(storeID uuid.UUID) string { return "products/" + storeID.String() + "/" }

// isImageKey reports whether CreateUpload could have made the key for the store.
func isImageKey(storeID uuid.UUID, key string) bool {
	name, ok := strings.CutPrefix(key, imagePrefix(storeID))
	if !ok {
		return false
	}

	for _, extension := range imageExtensions {
		if id, ok := strings.CutSuffix(name, extension); ok {
			parsed, err := uuid.Parse(id)
			return err == nil && parsed.String() == id
		}
	}

	return false
}
