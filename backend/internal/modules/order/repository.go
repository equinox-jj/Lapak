package order

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
	"github.com/equinox-jj/Lapak/backend/internal/modules/review"
	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
)

type Repository struct{ queries *db.Queries }

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{queries: db.New(pool)} }

// List returns the newest orders first.
func (r *Repository) List(ctx context.Context, of Party, f Filter, limit int) ([]Summary, error) {
	var (
		rows []db.ListBuyerOrdersRow
		err  error
	)

	if of.userID != nil {
		rows, err = r.queries.ListBuyerOrders(ctx, db.ListBuyerOrdersParams{
			UserID:   *of.userID,
			Status:   f.Status,
			BeforeID: f.BeforeID,
			MaxRows:  int64(limit),
		})
	} else {
		var found []db.ListStoreOrdersRow
		found, err = r.queries.ListStoreOrders(ctx, db.ListStoreOrdersParams{
			StoreID:  *of.storeID,
			Status:   f.Status,
			BeforeID: f.BeforeID,
			MaxRows:  int64(limit),
		})
		for _, row := range found {
			rows = append(rows, db.ListBuyerOrdersRow(row))
		}
	}
	if err != nil {
		return nil, fmt.Errorf("list orders: %w", err)
	}

	list := make([]Summary, len(rows))
	for i, row := range rows {
		list[i] = Summary{
			ID:            row.ID,
			Number:        row.OrderNumber,
			Status:        Status(row.Status),
			Store:         StoreRef{ID: row.StoreID, Name: row.StoreName, Slug: row.StoreSlug},
			RecipientName: row.RecipientName,
			ProductName:   row.ProductName,
			ImageKey:      row.ImageKey,
			Units:         int(row.Units),
			Total:         row.Total,
			CreatedAt:     row.CreatedAt,
		}
	}

	return list, nil
}

// Order returns ErrOrderNotFound for orders of others too.
func (r *Repository) Order(ctx context.Context, tx pgx.Tx, of Party, id uuid.UUID) (Order, error) {
	q := r.queries.WithTx(tx)
	row, err := q.GetOrder(ctx, db.GetOrderParams{ID: id, UserID: of.userID, StoreID: of.storeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, ErrOrderNotFound
	}
	if err != nil {
		return Order{}, fmt.Errorf("get order: %w", err)
	}

	o := Order{
		ID:              row.ID,
		Number:          row.OrderNumber,
		CheckoutID:      row.CheckoutID,
		Status:          Status(row.Status),
		Store:           StoreRef{ID: row.StoreID, Name: row.StoreName, Slug: row.StoreSlug},
		ShippingService: row.ShippingService,
		Subtotal:        row.Subtotal,
		ShippingFee:     row.ShippingFee,
		Discount:        row.Discount,
		Total:           row.Total,
		CreatedAt:       row.CreatedAt,
	}
	if err := json.Unmarshal(row.ShippingAddress, &o.Address); err != nil {
		return Order{}, fmt.Errorf("decode address of order %s: %w", id, err)
	}

	if o.Items, err = r.Items(ctx, tx, id); err != nil {
		return Order{}, err
	}

	if o.History, err = history(ctx, q, id, row.UserID, 0); err != nil {
		return Order{}, err
	}

	if o.Shipment, err = shipment(ctx, q, id); err != nil {
		return Order{}, err
	}

	refunds, err := q.ListOrderRefunds(ctx, id)
	if err != nil {
		return Order{}, fmt.Errorf("list order refunds: %w", err)
	}

	for _, refund := range refunds {
		o.Refunds = append(o.Refunds, Refund(refund))
	}

	return o, nil
}

func (r *Repository) Items(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) ([]Item, error) {
	rows, err := r.queries.WithTx(tx).ListOrderItems(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("list order items: %w", err)
	}

	items := make([]Item, len(rows))
	for i, row := range rows {
		items[i] = Item{
			ID:          row.ID,
			VariantID:   row.VariantID,
			ProductName: row.ProductName,
			ProductSlug: row.ProductSlug,
			ImageKey:    row.ImageKey,
			UnitPrice:   row.UnitPrice,
			Quantity:    int(row.Quantity),
		}
		if err := json.Unmarshal(row.Attributes, &items[i].Attributes); err != nil {
			return nil, fmt.Errorf("decode attributes of variant %s: %w", row.VariantID, err)
		}

		if row.ReviewID != nil {
			items[i].Review = &review.Review{
				ID:          *row.ReviewID,
				Rating:      int(*row.Rating),
				Comment:     row.Comment,
				SellerReply: row.SellerReply,
				CreatedAt:   *row.ReviewedAt,
			}
		}
	}

	return items, nil
}

// SalesByDay returns the days that have paid orders, oldest first.
func (r *Repository) SalesByDay(ctx context.Context, storeID uuid.UUID, from, to time.Time) ([]DaySales, error) {
	rows, err := r.queries.SumStoreDays(ctx, db.SumStoreDaysParams{
		StoreID: storeID,
		StartAt: startOf(from),
		EndAt:   startOf(to.AddDate(0, 0, 1)),
	})
	if err != nil {
		return nil, fmt.Errorf("sum sales by day: %w", err)
	}

	days := make([]DaySales, len(rows))
	for i, row := range rows {
		days[i] = DaySales{Day: row.Day, Revenue: row.Revenue, Orders: int(row.Orders)}
	}

	return days, nil
}

// TopProducts returns the products with the highest sales first.
func (r *Repository) TopProducts(
	ctx context.Context,
	storeID uuid.UUID,
	from, to time.Time,
	limit int,
) ([]ProductSales, error) {
	rows, err := r.queries.ListTopProducts(ctx, db.ListTopProductsParams{
		StoreID: storeID,
		StartAt: startOf(from),
		EndAt:   startOf(to.AddDate(0, 0, 1)),
		MaxRows: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list top products: %w", err)
	}

	products := make([]ProductSales, len(rows))
	for i, row := range rows {
		products[i] = ProductSales{
			ID:       row.ID,
			Name:     row.Name,
			Slug:     row.Slug,
			ImageKey: row.ImageKey,
			Units:    int(row.Units),
			Amount:   row.Sales,
		}
	}

	return products, nil
}

// startOf returns when a day begins in Jakarta, which has no daylight saving time.
func startOf(day time.Time) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.FixedZone("WIB", 7*60*60))
}

// BoughtItem returns the product of an item and the status of its order. It
// returns review.ErrItemNotFound for items of others too.
func (r *Repository) BoughtItem(ctx context.Context, userID, itemID uuid.UUID) (uuid.UUID, Status, error) {
	row, err := r.queries.GetBoughtItem(ctx, db.GetBoughtItemParams{ID: itemID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, "", review.ErrItemNotFound
	}
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("get bought item: %w", err)
	}

	return row.ProductID, Status(row.Status), nil
}

// ChangesAfter returns the changes that came after one, or all after 0. The
// caller must have checked that the buyer owns the order.
func (r *Repository) ChangesAfter(ctx context.Context, orderID, buyerID uuid.UUID, id int64) ([]Change, error) {
	return history(ctx, r.queries, orderID, buyerID, id)
}

func history(ctx context.Context, q *db.Queries, orderID, buyerID uuid.UUID, afterID int64) ([]Change, error) {
	rows, err := q.ListOrderHistory(ctx, db.ListOrderHistoryParams{OrderID: orderID, AfterID: afterID})
	if err != nil {
		return nil, fmt.Errorf("list order history: %w", err)
	}

	changes := make([]Change, len(rows))
	for i, row := range rows {
		by := byStore
		if row.ChangedBy == nil {
			by = bySystem
		} else if *row.ChangedBy == buyerID {
			by = byBuyer
		}

		changes[i] = Change{ID: row.ID, Status: Status(row.Status), By: by, Note: row.Note, CreatedAt: row.CreatedAt}
	}

	return changes, nil
}

// shipment returns nil when the order was not shipped.
func shipment(ctx context.Context, q *db.Queries, orderID uuid.UUID) (*Shipment, error) {
	row, err := q.GetShipment(ctx, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil //nolint:nilnil // most orders have none yet
	}
	if err != nil {
		return nil, fmt.Errorf("get shipment: %w", err)
	}

	s := &Shipment{Courier: row.Courier, DeliveredAt: row.DeliveredAt}
	if row.Service != nil {
		s.Service = *row.Service
	}

	if row.TrackingNumber != nil {
		s.TrackingNumber = *row.TrackingNumber
	}

	if row.ShippedAt != nil {
		s.ShippedAt = *row.ShippedAt
	}

	return s, nil
}

// Lock returns ErrOrderNotFound for orders of others too. No other transaction
// can change the order until this one ends.
func (r *Repository) Lock(ctx context.Context, tx pgx.Tx, of Party, id uuid.UUID) (locked, error) {
	row, err := r.queries.WithTx(tx).LockOrder(ctx, db.LockOrderParams{
		ID:      id,
		UserID:  of.userID,
		StoreID: of.storeID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return locked{}, ErrOrderNotFound
	}
	if err != nil {
		return locked{}, fmt.Errorf("lock order: %w", err)
	}

	return locked{
		ID:              row.ID,
		CheckoutID:      row.CheckoutID,
		Status:          Status(row.Status),
		Total:           row.Total,
		ShippingService: row.ShippingService,
	}, nil
}

// LockDue returns the orders that have been in this status for long enough to
// move on by themselves.
func (r *Repository) LockDue(ctx context.Context, tx pgx.Tx, status Status, limit int) ([]uuid.UUID, error) {
	q := r.queries.WithTx(tx)

	var (
		ids []uuid.UUID
		err error
	)

	if status == Shipped {
		ids, err = q.LockOrdersToDeliver(ctx, int64(limit))
	} else {
		ids, err = q.LockOrdersToComplete(ctx, int64(limit))
	}
	if err != nil {
		return nil, fmt.Errorf("lock %s orders that are due: %w", status, err)
	}

	return ids, nil
}

// Move is the only way to change the status of an order in this module. The
// order must be locked. It checks the lifecycle, writes the history and tells
// the other modules. by is nil when the system does it, and note may be empty.
func (r *Repository) Move(
	ctx context.Context,
	tx pgx.Tx,
	id uuid.UUID,
	from, to Status,
	by *uuid.UUID,
	note string,
) error {
	if err := from.check(to); err != nil {
		return err
	}

	q := r.queries.WithTx(tx)
	if err := q.SetOrderStatus(ctx, db.SetOrderStatusParams{ID: id, Status: string(to)}); err != nil {
		return fmt.Errorf("set order status: %w", err)
	}

	entry := db.LogOrderParams{OrderID: id, Status: string(to), ChangedBy: by}
	if note != "" {
		entry.Note = &note
	}

	if err := q.LogOrder(ctx, entry); err != nil {
		return fmt.Errorf("log order status: %w", err)
	}

	if to == Delivered {
		if err := q.SetShipmentDelivered(ctx, id); err != nil {
			return fmt.Errorf("set shipment delivered: %w", err)
		}
	}

	return outbox.Write(ctx, tx, TopicStatusChanged, StatusChanged{OrderID: id, Status: to, ChangedBy: by})
}

func (r *Repository) InsertShipment(ctx context.Context, tx pgx.Tx, orderID uuid.UUID, in ShipInput) error {
	err := r.queries.WithTx(tx).InsertShipment(ctx, db.InsertShipmentParams{
		OrderID:        orderID,
		Courier:        in.Courier,
		Service:        in.Service,
		TrackingNumber: in.TrackingNumber,
	})
	if err != nil {
		return fmt.Errorf("insert shipment: %w", err)
	}

	return nil
}
