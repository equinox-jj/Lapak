package order

import (
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/modules/review"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

var (
	// ErrOrderNotFound is also for orders of other users and stores.
	ErrOrderNotFound = apperr.New("ORDER_NOT_FOUND", "This order does not exist.")

	errTooManyStreams = &apperr.Error{
		Code:       "RATE_LIMITED",
		Detail:     fmt.Sprintf("You can follow at most %d orders at once.", maxStreams),
		RetryAfter: 30 * time.Second,
	}
)

// Status is a value of orders.status.
type Status string

const (
	AwaitingPayment Status = "awaiting_payment"
	Paid            Status = "paid"
	Processing      Status = "processing"
	Shipped         Status = "shipped"
	Delivered       Status = "delivered"
	Completed       Status = "completed"
	Cancelled       Status = "cancelled"
)

// next is the order lifecycle (BR-ORD-1). An order that awaits payment is not
// here: the checkout module moves all orders of a checkout together, to paid or
// cancelled.
var next = map[Status][]Status{
	Paid:       {Processing, Cancelled},
	Processing: {Shipped, Cancelled},
	Shipped:    {Delivered},
	Delivered:  {Completed},
}

// check returns INVALID_TRANSITION when the lifecycle does not allow the change.
func (s Status) check(to Status) error {
	if slices.Contains(next[s], to) {
		return nil
	}

	return apperr.New("INVALID_TRANSITION", "An order that is "+s.words()+" cannot become "+to.words()+".")
}

func (s Status) words() string {
	if s == AwaitingPayment {
		return "awaiting payment"
	}

	return string(s)
}

// TopicStatusChanged is written when this module moves an order.
const TopicStatusChanged = "order.status_changed"

type (
	// StatusChanged is the payload of TopicStatusChanged.
	StatusChanged struct {
		OrderID   uuid.UUID  `json:"orderId"`
		Status    Status     `json:"status"`
		ChangedBy *uuid.UUID `json:"changedBy,omitempty"` // nil when the system did it
	}

	// Party is the buyer or the store of an order. Make it with Buyer or Store.
	Party struct{ userID, storeID *uuid.UUID }

	Filter struct {
		Status   *string
		BeforeID *uuid.UUID // the last order of the previous page
	}

	// Summary is an order in a list.
	Summary struct {
		ID            uuid.UUID
		Number        string
		Status        Status
		Store         StoreRef
		RecipientName string
		ProductName   string // of the first item
		ImageKey      string // empty when there is none
		Units         int
		Total         int64 // rupiah, as all amounts
		CreatedAt     time.Time
	}

	StoreRef struct {
		ID         uuid.UUID
		Name, Slug string
	}

	// Order is a purchase as it was made: later changes of the products and the
	// address do not change it.
	Order struct {
		ID              uuid.UUID
		Number          string
		CheckoutID      uuid.UUID
		Status          Status
		Store           StoreRef
		Items           []Item
		Address         Address
		ShippingService string
		Subtotal        int64
		ShippingFee     int64
		Discount        int64
		Total           int64
		CreatedAt       time.Time
		History         []Change // oldest first
		Shipment        *Shipment
		Refunds         []Refund
	}

	Item struct {
		ID          uuid.UUID
		VariantID   uuid.UUID
		Attributes  map[string]string
		ProductName string
		ProductSlug string
		ImageKey    string // empty when there is none
		UnitPrice   int64
		Quantity    int
		Review      *review.Review
	}

	// Address is the snapshot in orders.shipping_address.
	Address struct {
		RecipientName string `json:"recipientName"`
		Phone         string `json:"phone"`
		Line1         string `json:"line1"`
		City          string `json:"city"`
		Province      string `json:"province"`
		PostalCode    string `json:"postalCode"`
	}

	Change struct {
		ID        int64 // later changes have higher ones
		Status    Status
		By        Actor
		Note      *string
		CreatedAt time.Time
	}

	// Actor is who changed an order. Buyers do not learn which employee it was.
	Actor string

	Shipment struct {
		ShipInput
		ShippedAt   time.Time
		DeliveredAt *time.Time
	}

	// ShipInput is what the store knows about a shipment.
	ShipInput struct {
		Courier        string
		Service        string // the one the buyer chose, when empty
		TrackingNumber string
	}

	Refund struct {
		Amount    int64
		Status    string
		CreatedAt time.Time
	}

	// Sales is what a store sold in a range of days.
	Sales struct {
		Revenue  int64
		Orders   int
		Days     []DaySales     // every day, oldest first
		Products []ProductSales // the best ones first
	}

	DaySales struct {
		Day     time.Time // midnight UTC, for a day in Jakarta
		Revenue int64
		Orders  int
	}

	ProductSales struct {
		ID         uuid.UUID
		Name, Slug string
		ImageKey   string // empty when there is none
		Units      int
		Amount     int64 // before discounts and without shipping
	}

	// locked is an order that no other transaction can change.
	locked struct {
		ID              uuid.UUID
		CheckoutID      uuid.UUID
		Status          Status
		Total           int64
		ShippingService string
	}
)

const (
	byBuyer  Actor = "buyer"
	byStore  Actor = "store"
	bySystem Actor = "system"
)

func Buyer(userID uuid.UUID) Party { return Party{userID: &userID} }

func Store(storeID uuid.UUID) Party { return Party{storeID: &storeID} }

func (i Item) Total() int64 { return i.UnitPrice * int64(i.Quantity) }

func (in ShipInput) check() error {
	var v validate.Fields
	v.Text("courier", in.Courier, 50)
	v.OptionalText("service", in.Service, 50)
	v.Text("trackingNumber", in.TrackingNumber, 100)
	return v.Err()
}
