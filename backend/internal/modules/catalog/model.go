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
		CreatedAt   time.Time
		UpdatedAt   time.Time
		Variants    []Variant // by SKU
		Images      []Image   // by position
	}

	Variant struct {
		ID          uuid.UUID
		SKU         string
		Attributes  map[string]string
		Price       int64 // rupiah
		WeightGrams int
		IsActive    bool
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
		Price    *Money
		IsActive *bool
	}

	// ProductFilter holds nil for filters that are not used.
	ProductFilter struct {
		Status   *string
		BeforeID *uuid.UUID // the last product of the previous page
	}
)
