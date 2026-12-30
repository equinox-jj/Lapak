package cart

import (
	"context"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/modules/inventory"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

type Service struct {
	pool *pgxpool.Pool
	repo *Repository
}

func NewService(pool *pgxpool.Pool, repo *Repository) *Service {
	return &Service{pool: pool, repo: repo}
}

// Cart returns an empty cart for owners who have none.
func (s *Service) Cart(ctx context.Context, owner Owner) (Cart, error) {
	return s.repo.Cart(ctx, owner)
}

// UserCart is for other modules, in their transaction.
func (s *Service) UserCart(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (Cart, error) {
	return s.repo.CartTx(ctx, tx, User(userID))
}

// SetItem adds a variant or changes its quantity. It does not reserve stock
// (BR-INV-3), so checkout checks again.
func (s *Service) SetItem(ctx context.Context, owner Owner, variantID uuid.UUID, quantity int) (Cart, error) {
	var v validate.Fields
	if quantity < 1 || quantity > maxQuantity {
		v.Add(apperr.Field{
			Name:    "quantity",
			Code:    "OUT_OF_RANGE",
			Message: "Must be from 1 to " + strconv.Itoa(maxQuantity) + ".",
		})
	}
	if err := v.Err(); err != nil {
		return Cart{}, err
	}

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.checkVariant(ctx, tx, owner, variantID, quantity); err != nil {
			return err
		}

		cartID, err := s.repo.Lock(ctx, tx, owner)
		if err != nil {
			return err
		}

		others, err := s.repo.CountOthers(ctx, tx, cartID, variantID)
		if err != nil {
			return err
		}

		if others >= maxItems {
			return ErrCartFull
		}

		return s.repo.SetItem(ctx, tx, cartID, variantID, quantity)
	})
	if err != nil {
		return Cart{}, err
	}

	return s.repo.Cart(ctx, owner)
}

// RemoveItem does nothing when the cart does not have the variant.
func (s *Service) RemoveItem(ctx context.Context, owner Owner, variantID uuid.UUID) (Cart, error) {
	if err := s.repo.DeleteItem(ctx, owner, variantID); err != nil {
		return Cart{}, err
	}

	return s.repo.Cart(ctx, owner)
}

// RemoveBought is for other modules, in their transaction. It subtracts the units
// from the user's cart, so what the user added after ordering stays.
func (s *Service) RemoveBought(ctx context.Context, tx pgx.Tx, userID uuid.UUID, items []inventory.Item) error {
	cartID, err := s.repo.Lock(ctx, tx, Owner{userID: &userID})
	if err != nil {
		return err
	}

	return s.repo.RemoveBought(ctx, tx, cartID, items)
}

// Merge moves a guest's cart into the user's. Quantities are added, up to the
// available stock. Items that the user cannot buy are left out. Merging again
// changes nothing, because the guest's cart is gone.
func (s *Service) Merge(ctx context.Context, userID uuid.UUID, guest Owner) (Cart, error) {
	user := User(userID)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		cartID, err := s.repo.Lock(ctx, tx, user)
		if err != nil {
			return err
		}

		return s.repo.Merge(ctx, tx, userID, cartID, guest)
	})
	if err != nil {
		return Cart{}, err
	}

	return s.repo.Cart(ctx, user)
}

func (s *Service) checkVariant(
	ctx context.Context,
	tx pgx.Tx,
	owner Owner,
	variantID uuid.UUID,
	quantity int,
) error {
	v, err := s.repo.Variant(ctx, tx, owner, variantID)
	if err != nil {
		return err
	}

	switch {
	case !v.IsSold:
		return ErrItemUnavailable
	case v.IsOwn:
		return ErrOwnStore // BR-CAT-8
	case quantity > v.Available:
		return insufficientStock(v.Available)
	default:
		return nil
	}
}
