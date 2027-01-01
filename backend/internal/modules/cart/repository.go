package cart

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
	"github.com/equinox-jj/Lapak/backend/internal/modules/inventory"
)

type Repository struct{ queries *db.Queries }

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{queries: db.New(pool)} }

func (r *Repository) Cart(ctx context.Context, owner Owner) (Cart, error) {
	return readCart(ctx, r.queries, owner)
}

func (r *Repository) CartTx(ctx context.Context, tx pgx.Tx, owner Owner) (Cart, error) {
	return readCart(ctx, r.queries.WithTx(tx), owner)
}

func readCart(ctx context.Context, q *db.Queries, owner Owner) (Cart, error) {
	rows, err := q.ListCartItems(ctx, db.ListCartItemsParams{
		UserID:     owner.userID,
		GuestToken: owner.guestHash,
	})
	if err != nil {
		return Cart{}, fmt.Errorf("list cart items: %w", err)
	}

	var cart Cart
	for _, row := range rows {
		item := Item{
			VariantID:   row.VariantID,
			SKU:         row.Sku,
			ProductID:   row.ProductID,
			ProductName: row.ProductName,
			ProductSlug: row.ProductSlug,
			ImageKey:    row.ImageKey,
			Price:       row.Price,
			WeightGrams: int(row.WeightGrams),
			Quantity:    int(row.Quantity),
			IsSold:      row.IsSold,
			Available:   int(row.Available),
		}
		if err := json.Unmarshal(row.Attributes, &item.Attributes); err != nil {
			return Cart{}, fmt.Errorf("decode attributes of variant %s: %w", row.VariantID, err)
		}

		// Rows of one store follow each other.
		last := len(cart.Stores) - 1
		if last < 0 || cart.Stores[last].ID != row.StoreID {
			cart.Stores = append(cart.Stores, StoreItems{
				ID:    row.StoreID,
				Name:  row.StoreName,
				Slug:  row.StoreSlug,
				IsOwn: row.IsOwn,
			})
			last++
		}

		cart.Stores[last].Items = append(cart.Stores[last].Items, item)
	}

	return cart, nil
}

// Lock returns the ID of the owner's cart, adding one when there is none. No
// other transaction can lock it until this one ends.
func (r *Repository) Lock(ctx context.Context, tx pgx.Tx, owner Owner) (uuid.UUID, error) {
	q := r.queries.WithTx(tx)

	var (
		id  uuid.UUID
		err error
	)

	if owner.userID != nil {
		id, err = q.LockUserCart(ctx, *owner.userID)
	} else {
		id, err = q.LockGuestCart(ctx, *owner.guestHash)
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("lock cart: %w", err)
	}

	return id, nil
}

// Variant returns ErrVariantNotFound when it does not exist.
func (r *Repository) Variant(ctx context.Context, tx pgx.Tx, owner Owner, id uuid.UUID) (Variant, error) {
	row, err := r.queries.WithTx(tx).GetCartVariant(ctx, db.GetCartVariantParams{
		VariantID: id,
		UserID:    owner.userID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Variant{}, ErrVariantNotFound
	}
	if err != nil {
		return Variant{}, fmt.Errorf("get cart variant: %w", err)
	}

	return Variant{IsSold: row.IsSold, IsOwn: row.IsOwn, Available: int(row.Available)}, nil
}

// CountOthers returns how many variants the cart has besides this one.
func (r *Repository) CountOthers(ctx context.Context, tx pgx.Tx, cartID, variantID uuid.UUID) (int64, error) {
	n, err := r.queries.WithTx(tx).CountOtherCartItems(ctx, db.CountOtherCartItemsParams{
		CartID:    cartID,
		VariantID: variantID,
	})
	if err != nil {
		return 0, fmt.Errorf("count cart items: %w", err)
	}

	return n, nil
}

func (r *Repository) SetItem(ctx context.Context, tx pgx.Tx, cartID, variantID uuid.UUID, quantity int) error {
	err := r.queries.WithTx(tx).SetCartItem(ctx, db.SetCartItemParams{
		CartID:    cartID,
		VariantID: variantID,
		Quantity:  int64(quantity),
	})
	if err != nil {
		return fmt.Errorf("set cart item: %w", err)
	}

	return nil
}

func (r *Repository) DeleteItem(ctx context.Context, owner Owner, variantID uuid.UUID) error {
	err := r.queries.DeleteCartItem(ctx, db.DeleteCartItemParams{
		VariantID:  variantID,
		UserID:     owner.userID,
		GuestToken: owner.guestHash,
	})
	if err != nil {
		return fmt.Errorf("delete cart item: %w", err)
	}

	return nil
}

// RemoveBought subtracts units from a locked cart. No variant may come twice.
func (r *Repository) RemoveBought(ctx context.Context, tx pgx.Tx, cartID uuid.UUID, items []inventory.Item) error {
	ids, quantities := make([]uuid.UUID, len(items)), make([]int64, len(items))
	for i, item := range items {
		ids[i], quantities[i] = item.VariantID, int64(item.Quantity)
	}

	q := r.queries.WithTx(tx)
	err := q.DeleteBoughtCartItems(ctx, db.DeleteBoughtCartItemsParams{
		CartID:     cartID,
		VariantIds: ids,
		Quantities: quantities,
	})
	if err != nil {
		return fmt.Errorf("delete bought cart items: %w", err)
	}

	err = q.SubtractBoughtCartItems(ctx, db.SubtractBoughtCartItemsParams{
		CartID:     cartID,
		VariantIds: ids,
		Quantities: quantities,
	})
	if err != nil {
		return fmt.Errorf("subtract bought cart items: %w", err)
	}

	return nil
}

// Merge moves the guest's items into the user's cart, which must be locked, and
// deletes the guest's cart. It does nothing when the guest has none.
func (r *Repository) Merge(ctx context.Context, tx pgx.Tx, userID, cartID uuid.UUID, guest Owner) error {
	q := r.queries.WithTx(tx)
	guestCartID, err := q.LockExistingGuestCart(ctx, *guest.guestHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock guest cart: %w", err)
	}

	err = q.MergeSharedCartItems(ctx, db.MergeSharedCartItemsParams{
		CartID:      cartID,
		GuestCartID: guestCartID,
		MaxQuantity: MaxQuantity,
	})
	if err != nil {
		return fmt.Errorf("merge shared cart items: %w", err)
	}

	count, err := r.CountOthers(ctx, tx, cartID, uuid.Nil) // every item
	if err != nil {
		return err
	}

	err = q.MergeNewCartItems(ctx, db.MergeNewCartItemsParams{
		CartID:      cartID,
		GuestCartID: guestCartID,
		UserID:      userID,
		MaxQuantity: MaxQuantity,
		Room:        max(maxItems-count, 0),
	})
	if err != nil {
		return fmt.Errorf("merge new cart items: %w", err)
	}

	if err := q.DeleteCart(ctx, guestCartID); err != nil {
		return fmt.Errorf("delete guest cart: %w", err)
	}

	return nil
}
