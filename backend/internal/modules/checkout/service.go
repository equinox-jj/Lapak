package checkout

import (
	"context"
	"slices"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/modules/auth"
	"github.com/equinox-jj/Lapak/backend/internal/modules/cart"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

type (
	// Accounts is the part of the auth module that checkout needs.
	Accounts interface {
		EmailVerified(ctx context.Context, userID uuid.UUID) (bool, error)
		Address(ctx context.Context, tx pgx.Tx, userID, id uuid.UUID) (auth.Address, error)
	}

	// Carts is the part of the cart module that checkout needs.
	Carts interface {
		UserCart(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (cart.Cart, error)
	}

	Service struct {
		pool     *pgxpool.Pool
		accounts Accounts
		carts    Carts
	}
)

func NewService(pool *pgxpool.Pool, accounts Accounts, carts Carts) *Service {
	return &Service{pool: pool, accounts: accounts, carts: carts}
}

// Preview returns what a checkout of the user's cart would cost. It fails when
// that checkout would, and changes nothing.
func (s *Service) Preview(ctx context.Context, userID uuid.UUID, in Input) (Quote, error) {
	verified, err := s.accounts.EmailVerified(ctx, userID)
	if err != nil {
		return Quote{}, err
	}

	if !verified {
		return Quote{}, ErrEmailNotVerified
	}

	if err := in.check(); err != nil {
		return Quote{}, err
	}

	var quote Quote
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := s.accounts.Address(ctx, tx, userID, in.AddressID); err != nil {
			return err
		}

		contents, err := s.carts.UserCart(ctx, tx, userID)
		if err != nil {
			return err
		}

		quote, err = quoteCart(contents, in)
		return err
	})
	if err != nil {
		return Quote{}, err
	}

	return quote, nil
}

// check finds what is wrong without looking at the cart.
func (in Input) check() error {
	var v validate.Fields
	if in.AddressID == uuid.Nil {
		v.Add(apperr.Field{Name: "addressId", Code: "REQUIRED", Message: "This field is required."})
	}

	for i, choice := range in.Shipping {
		if !isShippingService(choice.Service) {
			v.Add(apperr.Field{
				Name:    "shipping[" + strconv.Itoa(i) + "].service",
				Code:    "INVALID_FORMAT",
				Message: "Must be regular or express.",
			})
		}
	}

	if err := v.Err(); err != nil {
		return err
	}

	// There are no vouchers yet. Ignoring the code would hide that the customer
	// pays the full price.
	if in.VoucherCode != "" {
		return ErrVoucherInvalid
	}

	return nil
}

// quoteCart checks every item and calculates all amounts.
func quoteCart(c cart.Cart, in Input) (Quote, error) {
	if len(c.Stores) == 0 {
		return Quote{}, ErrCartEmpty
	}

	services, err := chosenServices(c, in.Shipping)
	if err != nil {
		return Quote{}, err
	}

	quote := Quote{Stores: make([]StoreQuote, len(c.Stores))}
	for i, store := range c.Stores {
		if store.IsOwn {
			return Quote{}, ErrOwnStore // BR-CAT-8
		}

		var grams int64
		for _, item := range store.Items {
			if !item.IsSold {
				return Quote{}, itemUnavailable(item)
			}

			if item.Quantity > item.Available {
				return Quote{}, insufficientStock(item)
			}

			grams += int64(item.WeightGrams) * int64(item.Quantity)
		}

		options := shippingOptions(grams)
		chosen := slices.IndexFunc(options, func(o ShippingOption) bool { return o.Service == services[store.ID] })
		quote.Stores[i] = StoreQuote{StoreItems: store, Options: options, Shipping: options[chosen]}
	}

	return quote, nil
}

// chosenServices returns the shipping service of each store in the cart. Stores
// without a choice get the default.
func chosenServices(c cart.Cart, choices []ShippingChoice) (map[uuid.UUID]string, error) {
	services := make(map[uuid.UUID]string, len(c.Stores))
	for _, store := range c.Stores {
		services[store.ID] = defaultService
	}

	var v validate.Fields
	seen := make(map[uuid.UUID]bool, len(choices))
	for i, choice := range choices {
		if _, ok := services[choice.StoreID]; !ok || seen[choice.StoreID] {
			v.Add(apperr.Field{
				Name:    "shipping[" + strconv.Itoa(i) + "].storeId",
				Code:    "INVALID_FORMAT",
				Message: "Must be a store in the cart, and only once.",
			})
			continue
		}

		seen[choice.StoreID] = true
		services[choice.StoreID] = choice.Service
	}

	return services, v.Err()
}
