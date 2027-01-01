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
	"github.com/equinox-jj/Lapak/backend/internal/modules/inventory"
	"github.com/equinox-jj/Lapak/backend/internal/modules/voucher"
	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

type (
	// Accounts is the part of the auth module that checkout needs.
	Accounts interface {
		EmailVerifiedTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (bool, error)
		Address(ctx context.Context, tx pgx.Tx, userID, id uuid.UUID) (auth.Address, error)
	}

	// Carts is the part of the cart module that checkout needs.
	Carts interface {
		UserCart(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (cart.Cart, error)
		RemoveBought(ctx context.Context, tx pgx.Tx, userID uuid.UUID, items []inventory.Item) error
	}

	// Stock is the part of the inventory module that checkout needs.
	Stock interface {
		Reserve(ctx context.Context, tx pgx.Tx, items []inventory.Item) error
		Release(ctx context.Context, tx pgx.Tx, items []inventory.Item) error
		Consume(ctx context.Context, tx pgx.Tx, refID uuid.UUID, items []inventory.Item) error
	}

	// Vouchers is the part of the voucher module that checkout needs.
	Vouchers interface {
		Quote(ctx context.Context, tx pgx.Tx, userID uuid.UUID, code string, s []voucher.Spending) (
			voucher.Discount, error)
		LockAndQuote(ctx context.Context, tx pgx.Tx, userID uuid.UUID, code string, s []voucher.Spending) (
			voucher.Discount, error)
		Redeem(ctx context.Context, tx pgx.Tx, d voucher.Discount, checkoutID, userID uuid.UUID) error
	}

	Service struct {
		pool     *pgxpool.Pool
		repo     *Repository
		accounts Accounts
		carts    Carts
		stock    Stock
		vouchers Vouchers
	}
)

func NewService(
	pool *pgxpool.Pool,
	repo *Repository,
	accounts Accounts,
	carts Carts,
	stock Stock,
	vouchers Vouchers,
) *Service {
	return &Service{pool: pool, repo: repo, accounts: accounts, carts: carts, stock: stock, vouchers: vouchers}
}

// Preview returns what a checkout of the user's cart would cost. It fails when
// that checkout would, except for the limits on unpaid ones, and changes nothing.
func (s *Service) Preview(ctx context.Context, userID uuid.UUID, in Input) (Quote, error) {
	var quote Quote
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if quote, _, err = s.quote(ctx, tx, userID, in); err != nil || in.VoucherCode == "" {
			return err
		}

		discount, err := s.vouchers.Quote(ctx, tx, userID, in.VoucherCode, quote.spending())
		quote.apply(discount)
		return err
	})
	if err != nil {
		return Quote{}, err
	}

	return quote, nil
}

// Create reserves the items in the user's cart and adds one order per store. The
// cart stays as it is, so that the user can order again when the checkout
// expires.
func (s *Service) Create(ctx context.Context, tx pgx.Tx, userID uuid.UUID, in Input) (Checkout, error) {
	return s.order(ctx, tx, userID, in, func(total int64) (uuid.UUID, error) {
		return s.repo.Insert(ctx, tx, userID, total)
	})
}

// Draft prepares a checkout of the user's cart for them to confirm (BR-PAY-3). The
// user gets a notification, but not when it renews the draft they have.
func (s *Service) Draft(ctx context.Context, userID uuid.UUID, voucherCode string) (Draft, error) {
	var draft Draft
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.checkVerified(ctx, tx, userID); err != nil {
			return err
		}

		quote, err := s.quoteItems(ctx, tx, userID, Input{})
		if err != nil {
			return err
		}

		if voucherCode != "" {
			discount, err := s.vouchers.Quote(ctx, tx, userID, voucherCode, quote.spending())
			if err != nil {
				return err
			}

			quote.apply(discount)
		}

		var isNew bool
		if draft, isNew, err = s.repo.SaveDraft(ctx, tx, userID, quote, voucherCode); err != nil || !isNew {
			return err
		}

		return outbox.Write(ctx, tx, TopicDrafted, Event{CheckoutID: draft.ID, UserID: userID})
	})
	if err != nil {
		return Draft{}, err
	}

	return draft, nil
}

// Confirm is Create for a draft. It orders what is in the cart now.
func (s *Service) Confirm(ctx context.Context, tx pgx.Tx, userID, id uuid.UUID, in Input) (Checkout, error) {
	locked, err := s.repo.Lock(ctx, tx, userID, id)
	if err != nil {
		return Checkout{}, err
	}

	if locked.Status != statusDraft || locked.IsLate {
		return Checkout{}, ErrNotDraft
	}

	return s.order(ctx, tx, userID, in, func(total int64) (uuid.UUID, error) {
		return id, s.repo.ConfirmDraft(ctx, tx, id, total)
	})
}

// order does the work of Create. begin returns the pending checkout for the orders.
func (s *Service) order(
	ctx context.Context,
	tx pgx.Tx,
	userID uuid.UUID,
	in Input,
	begin func(total int64) (uuid.UUID, error),
) (Checkout, error) {
	quote, address, err := s.quote(ctx, tx, userID, in)
	if err != nil {
		return Checkout{}, err
	}

	pending, err := s.repo.LockAndCountPending(ctx, tx, userID)
	if err != nil {
		return Checkout{}, err
	}

	if pending >= maxUnpaid {
		return Checkout{}, ErrTooManyUnpaid
	}

	var (
		items      []inventory.Item
		variantIDs []uuid.UUID
	)

	for _, store := range quote.Stores {
		for _, item := range store.Items {
			items = append(items, inventory.Item{VariantID: item.VariantID, Quantity: item.Quantity})
			variantIDs = append(variantIDs, item.VariantID)
		}
	}

	reserved, err := s.repo.Unpaid(ctx, tx, userID, variantIDs)
	if err != nil {
		return Checkout{}, err
	}

	if err := quote.checkHolding(reserved); err != nil {
		return Checkout{}, err
	}

	var discount voucher.Discount
	if in.VoucherCode != "" {
		discount, err = s.vouchers.LockAndQuote(ctx, tx, userID, in.VoucherCode, quote.spending())
		if err != nil {
			return Checkout{}, err
		}

		quote.apply(discount)
	}

	id, err := begin(quote.Total())
	if err != nil {
		return Checkout{}, err
	}

	if err := s.repo.InsertOrders(ctx, tx, userID, id, address, quote); err != nil {
		return Checkout{}, err
	}

	if in.VoucherCode != "" {
		if err := s.vouchers.Redeem(ctx, tx, discount, id, userID); err != nil {
			return Checkout{}, err
		}
	}

	created, err := s.repo.Checkout(ctx, tx, userID, id)
	if err != nil {
		return Checkout{}, err
	}

	// The quote did not lock the stock, so this can still find too little. It
	// comes last because it makes other buyers of the same items wait until the
	// transaction ends.
	if err := s.stock.Reserve(ctx, tx, items); err != nil {
		return Checkout{}, err
	}

	return created, nil
}

// Checkout returns one of the user's checkouts.
func (s *Service) Checkout(ctx context.Context, userID, id uuid.UUID) (Checkout, error) {
	var found Checkout
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		found, err = s.repo.Checkout(ctx, tx, userID, id)
		return err
	})
	if err != nil {
		return Checkout{}, err
	}

	return found, nil
}

// Lock is for other modules, in their transaction. It returns ErrCheckoutNotFound
// for checkouts of other users too.
func (s *Service) Lock(ctx context.Context, tx pgx.Tx, userID, id uuid.UUID) (Locked, error) {
	return s.repo.Lock(ctx, tx, userID, id)
}

// MarkPaid ends a checkout that is locked and pending. Its orders are paid, the
// stock is sold (BR-INV-4) and the user's cart loses what was bought.
func (s *Service) MarkPaid(ctx context.Context, tx pgx.Tx, userID, id uuid.UUID) error {
	items, err := s.repo.End(ctx, tx, id, paid, nil)
	if err != nil {
		return err
	}

	if err := s.carts.RemoveBought(ctx, tx, userID, items); err != nil {
		return err
	}

	if err := outbox.Write(ctx, tx, TopicPaid, Event{CheckoutID: id, UserID: userID}); err != nil {
		return err
	}

	// Last, because it makes buyers of the same items wait, as in Create.
	return s.stock.Consume(ctx, tx, id, items)
}

// quote checks everything that a checkout needs besides the voucher, and returns
// the address too.
func (s *Service) quote(ctx context.Context, tx pgx.Tx, userID uuid.UUID, in Input) (Quote, auth.Address, error) {
	if err := s.checkVerified(ctx, tx, userID); err != nil {
		return Quote{}, auth.Address{}, err
	}

	if err := in.check(); err != nil {
		return Quote{}, auth.Address{}, err
	}

	address, err := s.accounts.Address(ctx, tx, userID, in.AddressID)
	if err != nil {
		return Quote{}, auth.Address{}, err
	}

	quote, err := s.quoteItems(ctx, tx, userID, in)
	return quote, address, err
}

func (s *Service) checkVerified(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	verified, err := s.accounts.EmailVerifiedTx(ctx, tx, userID)
	if err != nil {
		return err
	}

	if !verified {
		return ErrEmailNotVerified
	}

	return nil
}

func (s *Service) quoteItems(ctx context.Context, tx pgx.Tx, userID uuid.UUID, in Input) (Quote, error) {
	contents, err := s.carts.UserCart(ctx, tx, userID)
	if err != nil {
		return Quote{}, err
	}

	return quoteCart(contents, in)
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

	return v.Err()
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
