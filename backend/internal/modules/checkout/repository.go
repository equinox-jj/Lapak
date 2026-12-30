package checkout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
	"github.com/equinox-jj/Lapak/backend/internal/modules/auth"
	"github.com/equinox-jj/Lapak/backend/internal/modules/inventory"
)

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

// shippingAddress is the snapshot in orders.shipping_address.
type shippingAddress struct {
	RecipientName string `json:"recipientName"`
	Phone         string `json:"phone"`
	Line1         string `json:"line1"`
	City          string `json:"city"`
	Province      string `json:"province"`
	PostalCode    string `json:"postalCode"`
}

// Insert adds the checkout, its orders with their items and history, and the
// reservations. It returns the ID of the checkout.
func (r *Repository) Insert(
	ctx context.Context,
	tx pgx.Tx,
	userID uuid.UUID,
	address auth.Address,
	quote Quote,
) (uuid.UUID, error) {
	addressJSON, err := json.Marshal(shippingAddress{
		RecipientName: address.RecipientName,
		Phone:         address.Phone,
		Line1:         address.Line1,
		City:          address.City,
		Province:      address.Province,
		PostalCode:    address.PostalCode,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("encode shipping address: %w", err)
	}

	q := db.New(tx)
	id, err := q.InsertCheckout(ctx, db.InsertCheckoutParams{UserID: userID, Total: quote.Total()})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert checkout: %w", err)
	}

	var items db.InsertOrderItemsParams
	for _, s := range quote.Stores {
		orderID, err := q.InsertOrder(ctx, db.InsertOrderParams{
			CheckoutID:      id,
			StoreID:         s.ID,
			ShippingAddress: addressJSON,
			ShippingService: s.Shipping.Service,
			Subtotal:        s.Subtotal(),
			ShippingFee:     s.Shipping.Fee,
			Discount:        s.Discount,
			Total:           s.Total(),
		})
		if err != nil {
			return uuid.Nil, fmt.Errorf("insert order: %w", err)
		}

		for _, item := range s.Items {
			items.OrderIds = append(items.OrderIds, orderID)
			items.VariantIds = append(items.VariantIds, item.VariantID)
			items.ProductNames = append(items.ProductNames, item.ProductName)
			items.UnitPrices = append(items.UnitPrices, item.Price)
			items.Quantities = append(items.Quantities, int64(item.Quantity))
		}
	}

	if err := q.InsertOrderItems(ctx, items); err != nil {
		return uuid.Nil, fmt.Errorf("insert order items: %w", err)
	}

	if err := q.InsertStockReservations(ctx, id); err != nil {
		return uuid.Nil, fmt.Errorf("insert stock reservations: %w", err)
	}

	err = q.LogCheckoutOrders(ctx, db.LogCheckoutOrdersParams{CheckoutID: id, ChangedBy: &userID})
	if err != nil {
		return uuid.Nil, fmt.Errorf("log order status: %w", err)
	}

	return id, nil
}

// Lock returns the user's checkout. No other transaction can change it until this
// one ends.
func (r *Repository) Lock(ctx context.Context, tx pgx.Tx, userID, id uuid.UUID) (Locked, error) {
	row, err := db.New(tx).LockCheckout(ctx, db.LockCheckoutParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Locked{}, ErrCheckoutNotFound
	}
	if err != nil {
		return Locked{}, fmt.Errorf("lock checkout: %w", err)
	}

	return Locked{Status: row.Status, Total: row.Total, IsLate: row.IsLate}, nil
}

// LockExpired returns an unpaid checkout whose time is up and its user, or zero
// when there is none besides those to skip.
func (r *Repository) LockExpired(ctx context.Context, tx pgx.Tx, skip []uuid.UUID) (id, userID uuid.UUID, err error) {
	row, err := db.New(tx).LockExpiredCheckout(ctx, skip)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("lock expired checkout: %w", err)
	}

	return row.ID, row.UserID, nil
}

// End gives a locked checkout, its orders and its reservations their next status.
// It returns the units that were still reserved, for the caller to release or
// consume. changedBy is nil when the system does it.
func (r *Repository) End(
	ctx context.Context,
	tx pgx.Tx,
	id uuid.UUID,
	to ending,
	changedBy *uuid.UUID,
) ([]inventory.Item, error) {
	q := db.New(tx)
	if err := q.CloseCheckout(ctx, db.CloseCheckoutParams{ID: id, Status: to.checkout}); err != nil {
		return nil, fmt.Errorf("close checkout: %w", err)
	}

	err := q.CloseCheckoutOrders(ctx, db.CloseCheckoutOrdersParams{CheckoutID: id, Status: to.orders})
	if err != nil {
		return nil, fmt.Errorf("close orders: %w", err)
	}

	err = q.LogCheckoutOrders(ctx, db.LogCheckoutOrdersParams{CheckoutID: id, ChangedBy: changedBy, Note: &to.note})
	if err != nil {
		return nil, fmt.Errorf("log order status: %w", err)
	}

	rows, err := q.CloseReservations(ctx, db.CloseReservationsParams{CheckoutID: id, Status: to.reservations})
	if err != nil {
		return nil, fmt.Errorf("close reservations: %w", err)
	}

	items := make([]inventory.Item, len(rows))
	for i, row := range rows {
		items[i] = inventory.Item{VariantID: row.VariantID, Quantity: int(row.Quantity)}
	}

	return items, nil
}

// Checkout returns ErrCheckoutNotFound for checkouts of other users too.
func (r *Repository) Checkout(ctx context.Context, tx pgx.Tx, userID, id uuid.UUID) (Checkout, error) {
	q := db.New(tx)
	row, err := q.GetCheckout(ctx, db.GetCheckoutParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Checkout{}, ErrCheckoutNotFound
	}
	if err != nil {
		return Checkout{}, fmt.Errorf("get checkout: %w", err)
	}

	orders, err := q.ListCheckoutOrders(ctx, id)
	if err != nil {
		return Checkout{}, fmt.Errorf("list checkout orders: %w", err)
	}

	c := Checkout{
		ID:        row.ID,
		Status:    row.Status,
		Total:     row.Total,
		ExpiresAt: row.ExpiresAt,
		Orders:    make([]Order, len(orders)),
	}
	for i, o := range orders {
		c.Orders[i] = Order{
			ID:              o.ID,
			Number:          o.OrderNumber,
			Status:          o.Status,
			StoreID:         o.StoreID,
			StoreName:       o.StoreName,
			StoreSlug:       o.StoreSlug,
			ShippingService: o.ShippingService,
			Subtotal:        o.Subtotal,
			ShippingFee:     o.ShippingFee,
			Discount:        o.Discount,
			Total:           o.Total,
		}
	}

	return c, nil
}
