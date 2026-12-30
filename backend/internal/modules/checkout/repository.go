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
