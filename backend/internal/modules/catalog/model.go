package catalog

import (
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

var (
	ErrCategoryNotFound    = apperr.New("CATEGORY_NOT_FOUND", "This category does not exist.")
	ErrCategoryNameTaken   = apperr.New("CONFLICT", "Another category in the same place has this name.")
	ErrCategoryHasChildren = apperr.New("CONFLICT", "The category has subcategories. Move or delete them first.")
	ErrCategoryHasProducts = apperr.New("CONFLICT", "The category has products. Move them first.")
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
)
