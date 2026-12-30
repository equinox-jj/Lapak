package catalog

import (
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

var (
	ErrCategoryNotFound    = apperr.New("CATEGORY_NOT_FOUND", "This category does not exist.")
	ErrCategoryNameTaken   = apperr.New("CONFLICT", "Another category in the same place has this name.")
	ErrCategoryHasChildren = apperr.New("CONFLICT", "The category has subcategories. Move or delete them first.")
	ErrCategoryHasProducts = apperr.New("CONFLICT", "The category has products. Move them first.")

	ErrProductNotFound  = apperr.New("PRODUCT_NOT_FOUND", "This product does not exist.")
	ErrVariantNotFound  = apperr.New("VARIANT_NOT_FOUND", "This variant does not exist.")
	ErrStoreNotApproved = apperr.New("STORE_NOT_APPROVED", "Only an approved store can publish products.")
	ErrProductBlocked   = apperr.New("INVALID_TRANSITION", "An admin blocked this product and must unblock it first.")
	ErrAlreadyBlocked   = apperr.New("INVALID_TRANSITION", "The product is already blocked.")
	ErrNotBlocked       = apperr.New("INVALID_TRANSITION", "The product is not blocked.")
	ErrSKUTaken         = apperr.New("CONFLICT", "Another variant has this SKU.")
	ErrTooManyVariants  = apperr.New("CONFLICT", "The product has the maximum number of variants.")
	ErrLastVariant      = apperr.New("CONFLICT", "A published product needs an active variant. Unpublish it first.")
	ErrLastImage        = apperr.New("CONFLICT", "A published product needs an image. Unpublish it first.")
	ErrImageUsed        = apperr.New("CONFLICT", "Another product has this image. Upload it again.")
)

// Values of products.status.
const (
	statusDraft    = "draft"
	statusActive   = "active"
	statusArchived = "archived"
	statusBlocked  = "blocked"
)

// Orders of the public catalog.
const (
	sortNewest    = "newest"
	sortPriceAsc  = "price_asc"
	sortPriceDesc = "price_desc"
)

type (
	Category struct {
		ID       uuid.UUID
		ParentID *uuid.UUID // nil at the top level
		Name     string
		Slug     string // never changes, so that links keep working
	}

	// CategoryChanges holds nil for fields that stay the same.
	CategoryChanges struct {
		Name   *string
		Parent *Parent
	}

	// Parent is where a category goes.
	Parent struct {
		ID *uuid.UUID // nil for the top level
	}

	Product struct {
		ID          uuid.UUID
		CategoryID  uuid.UUID
		Name        string
		Slug        string // never changes, so that links keep working
		Description string // may be empty
		Status      string
		BlockReason *string // nil unless it is blocked
		CreatedAt   time.Time
		UpdatedAt   time.Time
		Variants    []Variant // by SKU
		Images      []Image   // by position
	}

	Variant struct {
		ID                uuid.UUID
		SKU               string
		Attributes        map[string]string
		Price             int64 // rupiah
		WeightGrams       int
		IsActive          bool
		LowStockThreshold int // not read for the public catalog
	}

	Image struct {
		Key      string // in storage
		Position int
	}

	// Upload is how the client sends one file to storage.
	Upload struct {
		Key       string
		URL       string
		Headers   map[string]string
		ExpiresAt time.Time
	}

	// Money is an amount as the client wrote it, not checked yet.
	Money struct {
		Amount, Currency string
	}

	ProductInput struct {
		CategoryID  uuid.UUID // zero when it was left out
		Name        string
		Description string
		Variants    []VariantInput
	}

	VariantInput struct {
		SKU         string
		Attributes  map[string]string
		Price       Money
		WeightGrams int
	}

	// ProductChanges holds nil for fields that stay the same.
	ProductChanges struct {
		CategoryID  *uuid.UUID
		Name        *string
		Description *string // empty removes it
		Status      *string
	}

	// VariantChanges holds nil for fields that stay the same.
	VariantChanges struct {
		Price             *Money
		IsActive          *bool
		LowStockThreshold *int
	}

	// ProductFilter holds nil for filters that are not used.
	ProductFilter struct {
		Status   *string
		BeforeID *uuid.UUID // the last product of the previous page
	}

	// StoredProduct is a product with the store it belongs to.
	StoredProduct struct {
		Product
		Store StoreRef
	}

	// Listing is a product in the public catalog.
	Listing struct {
		ID       uuid.UUID
		Name     string
		Slug     string
		Price    int64 // rupiah, the lowest of the active variants
		ImageKey string
		Store    StoreRef
		InStock  bool
	}

	StoreRef struct {
		ID   uuid.UUID
		Name string
		Slug string
	}

	// ListingDetail is one product in the public catalog.
	ListingDetail struct {
		ID          uuid.UUID
		CategoryID  uuid.UUID
		Name        string
		Slug        string
		Description string // may be empty
		Store       StoreRef
		Variants    []ListingVariant // active ones, by SKU
		Images      []Image          // by position
		Rating      Rating
	}

	// Rating sums up the reviews of a product.
	Rating struct {
		Average float64 // one decimal, 0 without reviews
		Count   int
	}

	ListingVariant struct {
		Variant
		Available int
	}

	// Search holds nil for filters that are not used.
	Search struct {
		Query        *string
		CategorySlug *string // includes its subcategories
		StoreSlug    *string
		MinPrice     *int64
		MaxPrice     *int64
		Sort         string
		AfterID      *uuid.UUID // the last product of the previous page
	}
)
