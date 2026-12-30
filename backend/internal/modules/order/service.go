package order

import (
	"context"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/modules/inventory"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const (
	maxReasonLen = 500
	maxSalesDays = 366 // a leap year
	topProducts  = 5
)

type (
	// Checkouts is the part of the checkout module that orders need.
	Checkouts interface {
		Cancel(ctx context.Context, userID, id uuid.UUID, reason string) error
	}

	// Payments is the part of the payment module that orders need.
	Payments interface {
		RefundOrder(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) error
	}

	// Stock is the part of the inventory module that orders need.
	Stock interface {
		Return(ctx context.Context, tx pgx.Tx, refID uuid.UUID, items []inventory.Item) error
	}

	Service struct {
		pool      *pgxpool.Pool
		repo      *Repository
		checkouts Checkouts
		payments  Payments
		stock     Stock
	}
)

func NewService(
	pool *pgxpool.Pool,
	repo *Repository,
	checkouts Checkouts,
	payments Payments,
	stock Stock,
) *Service {
	return &Service{pool: pool, repo: repo, checkouts: checkouts, payments: payments, stock: stock}
}

// List returns one page of orders and whether there is more.
func (s *Service) List(ctx context.Context, of Party, f Filter, limit int) ([]Summary, bool, error) {
	list, err := s.repo.List(ctx, of, f, limit+1)
	if err != nil {
		return nil, false, err
	}

	if len(list) > limit {
		return list[:limit], true, nil
	}

	return list, false, nil
}

func (s *Service) Order(ctx context.Context, of Party, id uuid.UUID) (Order, error) {
	var o Order
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		o, err = s.repo.Order(ctx, tx, of, id)
		return err
	})
	if err != nil {
		return Order{}, err
	}

	return o, nil
}

// Sales returns what the store sold from one day to another, both included. The
// days are at midnight UTC.
func (s *Service) Sales(ctx context.Context, storeID uuid.UUID, from, to time.Time) (Sales, error) {
	if err := checkRange(from, to); err != nil {
		return Sales{}, err
	}

	sold, err := s.repo.SalesByDay(ctx, storeID, from, to)
	if err != nil {
		return Sales{}, err
	}

	products, err := s.repo.TopProducts(ctx, storeID, from, to, topProducts)
	if err != nil {
		return Sales{}, err
	}

	sales := Sales{Products: products}
	for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
		entry := DaySales{Day: day}
		if len(sold) > 0 && sold[0].Day.Equal(day) {
			entry, sold = sold[0], sold[1:]
		}

		sales.Days = append(sales.Days, entry)
		sales.Orders += entry.Orders
		sales.Revenue += entry.Revenue
	}

	return sales, nil
}

func checkRange(from, to time.Time) error {
	var v validate.Fields
	if to.Before(from) {
		v.Add(apperr.Field{Name: "to", Code: "OUT_OF_RANGE", Message: "Must not be before from."})
	} else if !to.Before(from.AddDate(0, 0, maxSalesDays)) {
		v.Add(apperr.Field{
			Name:    "to",
			Code:    "OUT_OF_RANGE",
			Message: "The range can have at most " + strconv.Itoa(maxSalesDays) + " days.",
		})
	}

	return v.Err()
}

// ReceivedItem returns the product of an item that the buyer has received. An
// order never leaves delivered and completed, so the answer stays true.
func (s *Service) ReceivedItem(ctx context.Context, userID, itemID uuid.UUID) (uuid.UUID, error) {
	productID, status, err := s.repo.BoughtItem(ctx, userID, itemID)
	if err != nil {
		return uuid.Nil, err
	}

	if status != Delivered && status != Completed {
		return uuid.Nil, apperr.New("CONFLICT", "This item was not delivered yet.")
	}

	return productID, nil
}

// ChangesAfter returns the changes of the buyer's order after one, or all after 0.
func (s *Service) ChangesAfter(ctx context.Context, userID, id uuid.UUID, changeID int64) ([]Change, error) {
	return s.repo.ChangesAfter(ctx, id, userID, changeID)
}

// Cancel ends an order that was not shipped, for its buyer (BR-ORD-2). The
// reason may be empty.
func (s *Service) Cancel(ctx context.Context, userID, id uuid.UUID, reason string) (Order, error) {
	var v validate.Fields
	v.OptionalMultilineText("reason", reason, maxReasonLen)
	if err := v.Err(); err != nil {
		return Order{}, err
	}

	o, err := s.Order(ctx, Buyer(userID), id)
	if err != nil {
		return Order{}, err
	}

	// The whole checkout ends, in the transaction of its module. That one locks
	// the checkout before its orders, so this one must not hold an order.
	if o.Status == AwaitingPayment {
		if err := s.checkouts.Cancel(ctx, userID, o.CheckoutID, reason); err != nil {
			return Order{}, err
		}

		return s.Order(ctx, Buyer(userID), id)
	}

	if reason == "" {
		reason = "The buyer cancelled."
	}

	return s.change(ctx, Buyer(userID), id, func(tx pgx.Tx, order locked) error {
		if err := s.repo.Move(ctx, tx, id, order.Status, Cancelled, &userID, reason); err != nil {
			return err
		}

		if order.Total > 0 {
			if err := s.payments.RefundOrder(ctx, tx, id); err != nil {
				return err
			}
		}

		// Last, because it makes buyers of the same items wait.
		return s.returnStock(ctx, tx, id)
	})
}

func (s *Service) returnStock(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) error {
	sold, err := s.repo.Items(ctx, tx, orderID)
	if err != nil {
		return err
	}

	items := make([]inventory.Item, len(sold))
	for i, item := range sold {
		items[i] = inventory.Item{VariantID: item.VariantID, Quantity: item.Quantity}
	}

	return s.stock.Return(ctx, tx, orderID, items)
}

// ConfirmDelivery is the buyer saying that the goods arrived.
func (s *Service) ConfirmDelivery(ctx context.Context, userID, id uuid.UUID) (Order, error) {
	return s.change(ctx, Buyer(userID), id, func(tx pgx.Tx, order locked) error {
		return s.repo.Move(ctx, tx, id, order.Status, Delivered, &userID, "")
	})
}

// Accept is the store starting to prepare the order. The user works there.
func (s *Service) Accept(ctx context.Context, storeID, userID, id uuid.UUID) (Order, error) {
	return s.change(ctx, Store(storeID), id, func(tx pgx.Tx, order locked) error {
		return s.repo.Move(ctx, tx, id, order.Status, Processing, &userID, "")
	})
}

// Ship is the store handing the order to a courier.
func (s *Service) Ship(ctx context.Context, storeID, userID, id uuid.UUID, in ShipInput) (Order, error) {
	if err := in.check(); err != nil {
		return Order{}, err
	}

	return s.change(ctx, Store(storeID), id, func(tx pgx.Tx, order locked) error {
		if err := s.repo.Move(ctx, tx, id, order.Status, Shipped, &userID, ""); err != nil {
			return err
		}

		if in.Service == "" {
			in.Service = order.ShippingService
		}

		return s.repo.InsertShipment(ctx, tx, id, in)
	})
}

// change locks the order, calls do and returns the order as it is then.
func (s *Service) change(
	ctx context.Context,
	of Party,
	id uuid.UUID,
	do func(tx pgx.Tx, order locked) error,
) (Order, error) {
	var o Order
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		order, err := s.repo.Lock(ctx, tx, of, id)
		if err != nil {
			return err
		}

		if err := do(tx, order); err != nil {
			return err
		}

		o, err = s.repo.Order(ctx, tx, of, id)
		return err
	})
	if err != nil {
		return Order{}, err
	}

	return o, nil
}
