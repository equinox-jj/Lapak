package checkout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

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

// LockAndCountPending returns how many unpaid checkouts the user has. The user's
// other checkouts wait until the transaction ends.
func (r *Repository) LockAndCountPending(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (int64, error) {
	q := db.New(tx)
	if err := q.LockUser(ctx, userID); err != nil {
		return 0, fmt.Errorf("lock user: %w", err)
	}

	// A later statement, which sees what the others did.
	n, err := q.CountPendingCheckouts(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("count pending checkouts: %w", err)
	}

	return n, nil
}

// Unpaid returns what the user reserved of these variants without paying, by variant.
// Call it after LockAndCountPending, so that no other checkout can add to it.
func (r *Repository) Unpaid(
	ctx context.Context,
	tx pgx.Tx,
	userID uuid.UUID,
	variantIDs []uuid.UUID,
) (map[uuid.UUID]unpaid, error) {
	rows, err := db.New(tx).ListUnpaidReservations(ctx, db.ListUnpaidReservationsParams{
		UserID:     userID,
		VariantIds: variantIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("list unpaid reservations: %w", err)
	}

	reserved := make(map[uuid.UUID]unpaid, len(rows))
	for _, row := range rows {
		reserved[row.VariantID] = unpaid{held: int(row.Held), times: int(row.Times)}
	}

	return reserved, nil
}

// Insert adds a pending checkout without orders.
func (r *Repository) Insert(ctx context.Context, tx pgx.Tx, userID uuid.UUID, total int64) (uuid.UUID, error) {
	id, err := db.New(tx).InsertCheckout(ctx, db.InsertCheckoutParams{UserID: userID, Total: total})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert checkout: %w", err)
	}

	return id, nil
}

// SaveDraft adds the user's draft, or renews the one they have. It reports whether
// the draft is new.
func (r *Repository) SaveDraft(
	ctx context.Context,
	tx pgx.Tx,
	userID uuid.UUID,
	quote Quote,
	voucherCode string,
) (Draft, bool, error) {
	params := db.SaveDraftCheckoutParams{UserID: userID, Total: quote.Total()}
	if voucherCode != "" {
		params.VoucherCode = &voucherCode
	}

	row, err := db.New(tx).SaveDraftCheckout(ctx, params)
	if err != nil {
		return Draft{}, false, fmt.Errorf("save draft checkout: %w", err)
	}

	return Draft{ID: row.ID, ExpiresAt: row.ExpiresAt, Quote: quote}, row.IsNew, nil
}

// ConfirmDraft makes a locked draft pending.
func (r *Repository) ConfirmDraft(ctx context.Context, tx pgx.Tx, id uuid.UUID, total int64) error {
	err := db.New(tx).ConfirmDraftCheckout(ctx, db.ConfirmDraftCheckoutParams{ID: id, Total: total})
	if err != nil {
		return fmt.Errorf("confirm draft checkout: %w", err)
	}

	return nil
}

// CancelDraft ends a locked draft, which has nothing to give back.
func (r *Repository) CancelDraft(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	err := db.New(tx).CloseCheckout(ctx, db.CloseCheckoutParams{ID: id, Status: statusCancelled})
	if err != nil {
		return fmt.Errorf("cancel draft checkout: %w", err)
	}

	return nil
}

func (r *Repository) ExpireDrafts(ctx context.Context, pool *pgxpool.Pool) error {
	if err := db.New(pool).ExpireDraftCheckouts(ctx); err != nil {
		return fmt.Errorf("expire draft checkouts: %w", err)
	}

	return nil
}

// InsertOrders adds the orders of a pending checkout, with their items, history and
// reservations.
func (r *Repository) InsertOrders(
	ctx context.Context,
	tx pgx.Tx,
	userID, id uuid.UUID,
	address auth.Address,
	quote Quote,
) error {
	addressJSON, err := json.Marshal(shippingAddress{
		RecipientName: address.RecipientName,
		Phone:         address.Phone,
		Line1:         address.Line1,
		City:          address.City,
		Province:      address.Province,
		PostalCode:    address.PostalCode,
	})
	if err != nil {
		return fmt.Errorf("encode shipping address: %w", err)
	}

	q := db.New(tx)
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
			return fmt.Errorf("insert order: %w", err)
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
		return fmt.Errorf("insert order items: %w", err)
	}

	if err := q.InsertStockReservations(ctx, id); err != nil {
		return fmt.Errorf("insert stock reservations: %w", err)
	}

	err = q.LogCheckoutOrders(ctx, db.LogCheckoutOrdersParams{CheckoutID: id, ChangedBy: &userID})
	if err != nil {
		return fmt.Errorf("log order status: %w", err)
	}

	return nil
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

	return Locked{
		Status:    row.Status,
		Total:     row.Total,
		IsLate:    row.IsLate,
		ExpiresAt: row.ExpiresAt,
	}, nil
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
	if row.VoucherCode != nil {
		c.VoucherCode = *row.VoucherCode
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
