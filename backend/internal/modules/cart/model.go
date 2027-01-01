package cart

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

const (
	// MaxQuantity is how many of one variant a cart can have. Checkout also uses it
	// for what a user's unpaid checkouts hold together (BR-PAY-9).
	MaxQuantity = 20

	maxItems = 100 // different variants in one cart
)

var (
	ErrVariantNotFound = apperr.New("VARIANT_NOT_FOUND", "This variant does not exist.")
	ErrItemUnavailable = apperr.New("ITEM_UNAVAILABLE", "This item is no longer sold.")
	ErrOwnStore        = apperr.New("ITEM_UNAVAILABLE", "You cannot buy from your own store.")
	ErrCartFull        = apperr.New("CONFLICT", fmt.Sprintf("A cart can have at most %d different items.", maxItems))
)

var guestToken = regexp.MustCompile(`^[A-Za-z0-9_-]{32,128}$`)

type (
	// Owner is a user or a guest. Make one with User or Guest.
	Owner struct {
		userID    *uuid.UUID
		guestHash *string
	}

	Cart struct {
		Stores []StoreItems // by name
	}

	// StoreItems is the part of a cart that one store sells.
	StoreItems struct {
		ID    uuid.UUID
		Name  string
		Slug  string
		IsOwn bool   // the user owns the store
		Items []Item // by product name
	}

	Item struct {
		VariantID   uuid.UUID
		SKU         string
		Attributes  map[string]string
		ProductID   uuid.UUID
		ProductName string
		ProductSlug string
		ImageKey    string // empty when the product has no image
		Price       int64  // rupiah, now
		WeightGrams int
		Quantity    int
		IsSold      bool // false when it was unpublished, blocked or deactivated
		Available   int
	}

	// Variant is what decides whether an item can go in a cart.
	Variant struct {
		IsSold    bool
		IsOwn     bool // the user owns the store
		Available int
	}
)

func User(id uuid.UUID) Owner { return Owner{userID: &id} }

// Guest reports false when the token is too short to be hard to guess, or has
// other characters than letters, digits, - and _. Only its hash is stored,
// because the token opens the cart.
func Guest(token string) (Owner, bool) {
	sum := sha256.Sum256([]byte(token))
	return Owner{guestHash: new(hex.EncodeToString(sum[:]))}, guestToken.MatchString(token)
}

func (i Item) Total() int64 { return i.Price * int64(i.Quantity) }

// Subtotal leaves out items that are no longer sold.
func (s StoreItems) Subtotal() int64 {
	var sum int64
	for _, i := range s.Items {
		if i.IsSold {
			sum += i.Total()
		}
	}

	return sum
}

func insufficientStock(available int) error {
	if available < 1 {
		return apperr.New("INSUFFICIENT_STOCK", "This item is sold out.")
	}

	return apperr.New("INSUFFICIENT_STOCK", fmt.Sprintf("Only %d left.", available))
}
