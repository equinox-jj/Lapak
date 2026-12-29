package inventory

import (
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

var (
	ErrVariantNotFound   = apperr.New("VARIANT_NOT_FOUND", "This variant does not exist.")
	ErrInsufficientStock = apperr.New("INSUFFICIENT_STOCK", "There is not enough stock.")
	ErrStockReserved     = apperr.New("INSUFFICIENT_STOCK", "Stock cannot go below the units reserved for buyers.")
	ErrTooMuchStock      = apperr.New("CONFLICT", "A variant can have at most 1000000 units.")
)

// Values of stock_movements.reason.
const (
	reasonRestock    = "restock"
	reasonAdjustment = "adjustment"
	reasonSale       = "sale"
	reasonReturn     = "return"
)

// TopicLowStock is written once each time the available stock of a variant falls
// to its threshold.
const TopicLowStock = "inventory.low_stock"

type (
	// Stock is a variant with its stock.
	Stock struct {
		VariantID   uuid.UUID
		SKU         string
		Attributes  map[string]string
		IsActive    bool
		ProductID   uuid.UUID
		ProductName string
		Level
	}

	// Level is how many units there are.
	Level struct {
		OnHand            int
		Reserved          int // for orders that are not paid yet
		LowStockThreshold int
	}

	Filter struct {
		OnlyLow bool
		AfterID *uuid.UUID // the last variant of the previous page, or nil
	}

	// Item is a number of units of one variant.
	Item struct {
		VariantID uuid.UUID
		Quantity  int
	}

	// LowStock is the payload of TopicLowStock.
	LowStock struct {
		VariantID uuid.UUID `json:"variantId"`
		Available int       `json:"available"`
	}
)

// Available is what buyers can still order (BR-INV-1).
func (l Level) Available() int { return l.OnHand - l.Reserved }
