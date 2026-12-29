package catalog

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/slug"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const (
	maxQueryLen    = 100
	minSuggestLen  = 2
	maxSuggestions = 8
	maxSimilar     = 8
)

// SearchProducts returns one page of visible products and whether there are
// more. The limit must be valid; v holds problems found while reading the query.
func (s *Service) SearchProducts(
	ctx context.Context,
	v *validate.Fields,
	in Search,
	limit int,
) ([]Listing, bool, error) {
	in.Query = cleanQuery(v, in.Query)
	checkPriceFilter(v, "minPrice", in.MinPrice)
	checkPriceFilter(v, "maxPrice", in.MaxPrice)
	if !slices.Contains([]string{sortNewest, sortPriceAsc, sortPriceDesc}, in.Sort) {
		v.Add(apperr.Field{
			Name:    "sort",
			Code:    "INVALID_FORMAT",
			Message: "Must be newest, price_asc or price_desc.",
		})
	}

	if err := v.Err(); err != nil {
		return nil, false, err
	}

	if in.StoreSlug != nil && !slug.Valid(*in.StoreSlug) {
		return nil, false, nil
	}

	var categoryIDs []uuid.UUID
	if in.CategorySlug != nil {
		if !slug.Valid(*in.CategorySlug) {
			return nil, false, nil
		}

		var err error
		if categoryIDs, err = s.repo.CategoryBranch(ctx, *in.CategorySlug); err != nil {
			return nil, false, err
		}

		if len(categoryIDs) == 0 {
			return nil, false, nil
		}
	}

	listings, err := s.repo.Search(ctx, in, categoryIDs, limit+1)
	if err != nil {
		return nil, false, err
	}

	if len(listings) > limit {
		return listings[:limit], true, nil
	}

	return listings, false, nil
}

// Listing returns ErrProductNotFound unless the product is visible (BR-CAT-3).
func (s *Service) Listing(ctx context.Context, slug string) (ListingDetail, error) {
	p, err := s.visibleProduct(ctx, slug)
	if err != nil {
		return ListingDetail{}, err
	}

	if err := s.repo.AddListingDetails(ctx, &p); err != nil {
		return ListingDetail{}, err
	}

	return p, nil
}

// VisibleProductID returns ErrProductNotFound unless the product is visible.
func (s *Service) VisibleProductID(ctx context.Context, slug string) (uuid.UUID, error) {
	p, err := s.visibleProduct(ctx, slug)
	return p.ID, err
}

// SimilarProducts returns the newest other products of the same category.
func (s *Service) SimilarProducts(ctx context.Context, slug string) ([]Listing, error) {
	p, err := s.visibleProduct(ctx, slug)
	if err != nil {
		return nil, err
	}

	// One more, because the product itself may be among them.
	listings, err := s.repo.Search(ctx, Search{Sort: sortNewest}, []uuid.UUID{p.CategoryID}, maxSimilar+1)
	if err != nil {
		return nil, err
	}

	listings = slices.DeleteFunc(listings, func(l Listing) bool { return l.ID == p.ID })
	return listings[:min(len(listings), maxSimilar)], nil
}

// SuggestProducts returns names with words that start like the words typed.
func (s *Service) SuggestProducts(ctx context.Context, query string) ([]string, error) {
	query = strings.TrimSpace(query)

	var v validate.Fields
	v.Text("q", query, maxQueryLen)
	if query != "" && utf8.RuneCountInString(query) < minSuggestLen {
		v.Add(apperr.Field{
			Name:    "q",
			Code:    "TOO_SHORT",
			Message: "Must be at least " + strconv.Itoa(minSuggestLen) + " characters.",
		})
	}

	if err := v.Err(); err != nil {
		return nil, err
	}

	prefixes := prefixQuery(query)
	if prefixes == "" {
		return []string{}, nil
	}

	return s.repo.SuggestNames(ctx, prefixes, maxSuggestions)
}

func (s *Service) visibleProduct(ctx context.Context, productSlug string) (ListingDetail, error) {
	if !slug.Valid(productSlug) {
		return ListingDetail{}, ErrProductNotFound
	}

	return s.repo.Listing(ctx, productSlug)
}

// prefixQuery turns "rain sne" into the tsquery "rain:* & sne:*". It keeps only
// letters and digits, so the text cannot add operators. It is empty when nothing
// is left.
func prefixQuery(text string) string {
	words := strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	})
	if len(words) == 0 {
		return ""
	}

	return strings.Join(words, ":* & ") + ":*"
}

// cleanQuery returns nil when there is nothing to search for.
func cleanQuery(v *validate.Fields, query *string) *string {
	if query == nil {
		return nil
	}

	text := strings.TrimSpace(*query)
	v.OptionalText("q", text, maxQueryLen)
	if text == "" {
		return nil
	}

	return &text
}

func checkPriceFilter(v *validate.Fields, name string, price *int64) {
	if price != nil && *price < 0 {
		v.Add(apperr.Field{Name: name, Code: "OUT_OF_RANGE", Message: "Must not be negative."})
	}
}
