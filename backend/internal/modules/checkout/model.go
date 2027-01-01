package checkout

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/modules/cart"
	"github.com/equinox-jj/Lapak/backend/internal/modules/voucher"
)

var (
	ErrEmailNotVerified = apperr.New("EMAIL_NOT_VERIFIED", "Verify your email before checking out.")
	ErrCheckoutNotFound = apperr.New("CHECKOUT_NOT_FOUND", "This checkout does not exist.")
	ErrNotPending       = apperr.New("INVALID_TRANSITION", "Only an unpaid checkout can be cancelled.")
	ErrCartEmpty        = apperr.New("CONFLICT", "Your cart is empty.")
	ErrNotDraft         = apperr.New("INVALID_TRANSITION", "This draft was already confirmed, cancelled or is too old.")
	ErrTooManyUnpaid    = apperr.New("CONFLICT",
		fmt.Sprintf("You have %d unpaid checkouts. Pay or cancel one first.", maxUnpaid))
	ErrOwnStore = apperr.New("ITEM_UNAVAILABLE", "You cannot buy from your own store.")
)

// Values of checkouts.status that this module compares.
const (
	statusDraft     = "draft"
	statusPending   = "pending"
	statusCancelled = "cancelled"
)

// maxUnpaid is how many unpaid checkouts a user can have, because each holds stock
// (BR-PAY-8).
const maxUnpaid = 3

// maxTimesUnpaid is how often a user can reserve the same variant in 24 hours
// without paying (BR-PAY-10).
const maxTimesUnpaid = 5

const (
	// TopicExpired is written when a checkout was not paid in time.
	TopicExpired = "checkout.expired"

	// TopicDrafted is written when an assistant prepared a checkout to review.
	TopicDrafted = "checkout.drafted"

	// TopicPaid is written when a checkout was paid.
	TopicPaid = "checkout.paid"
)

// The ways in which a pending checkout ends.
var (
	paid = ending{
		checkout: "paid", orders: "paid", reservations: "consumed", note: "The payment arrived.",
	}
	expired = ending{
		checkout: "expired", orders: "cancelled", reservations: "released", note: "The payment time ran out.",
	}
	cancelled = ending{
		checkout:     statusCancelled,
		orders:       "cancelled",
		reservations: "released",
		note:         "The buyer cancelled before paying.",
	}
)

type (
	// Event is the payload of every topic above.
	Event struct {
		CheckoutID uuid.UUID `json:"checkoutId"`
		UserID     uuid.UUID `json:"userId"`
	}

	// ending has the last status of the checkout and what belongs to it.
	ending struct{ checkout, orders, reservations, note string }

	// Locked is a checkout that no other transaction can change.
	Locked struct {
		Status string
		Total  int64 // rupiah
		IsLate bool  // the payment time ran out, maybe before the worker saw it

		ExpiresAt time.Time
	}

	// unpaid is what a user reserved of one variant without paying.
	unpaid struct {
		held  int // units, now
		times int // checkouts, now or in the last 24 hours
	}

	// Input is what the client chooses. Prices and totals are never taken from
	// it (BR-PRC-1).
	Input struct {
		AddressID   uuid.UUID // zero when it was left out
		Shipping    []ShippingChoice
		VoucherCode string // may be empty
	}

	ShippingChoice struct {
		StoreID uuid.UUID
		Service string
	}

	// Quote is what the items in a cart cost now.
	Quote struct {
		Stores []StoreQuote
	}

	// StoreQuote becomes one order.
	StoreQuote struct {
		cart.StoreItems
		Options  []ShippingOption
		Shipping ShippingOption // the chosen one
		Discount int64          // rupiah, on the items
	}

	// Checkout is one payment for the orders of one or more stores.
	Checkout struct {
		ID        uuid.UUID
		Status    string
		Total     int64 // rupiah
		ExpiresAt time.Time
		Orders    []Order // by store name

		VoucherCode string // only for a draft, and may be empty
	}

	// Draft is a checkout that an assistant prepared. It holds nothing, and has no
	// address yet.
	Draft struct {
		ID        uuid.UUID
		ExpiresAt time.Time
		Quote     Quote // with the default shipping
	}

	Order struct {
		ID              uuid.UUID
		Number          string
		Status          string
		StoreID         uuid.UUID
		StoreName       string
		StoreSlug       string
		ShippingService string
		Subtotal        int64 // rupiah, as all amounts
		ShippingFee     int64
		Discount        int64
		Total           int64
	}
)

// IsPending reports whether a payment can still make it paid.
func (l Locked) IsPending() bool { return l.Status == statusPending }

func (s StoreQuote) Total() int64 { return s.Subtotal() + s.Shipping.Fee - s.Discount }

func (q Quote) Subtotal() int64 {
	var sum int64
	for _, s := range q.Stores {
		sum += s.Subtotal()
	}

	return sum
}

func (q Quote) ShippingFee() int64 {
	var sum int64
	for _, s := range q.Stores {
		sum += s.Shipping.Fee
	}

	return sum
}

func (q Quote) Discount() int64 {
	var sum int64
	for _, s := range q.Stores {
		sum += s.Discount
	}

	return sum
}

// Total follows BR-PRC-2.
func (q Quote) Total() int64 { return q.Subtotal() + q.ShippingFee() - q.Discount() }

// spending is what a voucher can take something off (BR-PRC-4).
func (q Quote) spending() []voucher.Spending {
	list := make([]voucher.Spending, len(q.Stores))
	for i, s := range q.Stores {
		list[i] = voucher.Spending{StoreID: s.ID, Subtotal: s.Subtotal()}
	}

	return list
}

func (q Quote) apply(d voucher.Discount) {
	for i, amount := range d.Amounts {
		q.Stores[i].Discount = amount
	}
}

// checkHolding refuses what would keep too much stock from other buyers. The map is
// by variant.
func (q Quote) checkHolding(reserved map[uuid.UUID]unpaid) error {
	for _, s := range q.Stores {
		for _, item := range s.Items {
			u := reserved[item.VariantID]
			if u.held+item.Quantity > cart.MaxQuantity {
				return tooManyHeld(item)
			}

			if u.times >= maxTimesUnpaid {
				return tooOftenUnpaid(item)
			}
		}
	}

	return nil
}

func tooManyHeld(i cart.Item) error {
	return apperr.New("CONFLICT", fmt.Sprintf("You can have at most %d of %s (%s) in unpaid checkouts.",
		cart.MaxQuantity, i.ProductName, i.SKU))
}

func tooOftenUnpaid(i cart.Item) error {
	return apperr.New("CONFLICT", fmt.Sprintf(
		"You ordered %s (%s) %d times without paying. Pay for an open checkout or try again in 24 hours.",
		i.ProductName, i.SKU, maxTimesUnpaid))
}

func itemUnavailable(i cart.Item) error {
	return apperr.New("ITEM_UNAVAILABLE", fmt.Sprintf("%s (%s) is no longer sold.", i.ProductName, i.SKU))
}

func insufficientStock(i cart.Item) error {
	if i.Available < 1 {
		return apperr.New("INSUFFICIENT_STOCK", fmt.Sprintf("%s (%s) is sold out.", i.ProductName, i.SKU))
	}

	return apperr.New("INSUFFICIENT_STOCK",
		fmt.Sprintf("Only %d of %s (%s) left.", i.Available, i.ProductName, i.SKU))
}
