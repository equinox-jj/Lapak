package voucher

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

// Values of vouchers.discount_type.
const (
	typePercent = "percent"
	typeFixed   = "fixed"
)

type Repository struct{ queries *db.Queries }

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{queries: db.New(pool)} }

// Insert returns ErrCodeTaken when any store or the platform uses the code.
func (r *Repository) Insert(ctx context.Context, tx pgx.Tx, v Voucher) (Voucher, error) {
	params := db.InsertVoucherParams{
		StoreID:       v.StoreID,
		Code:          v.Code,
		DiscountType:  typeFixed,
		DiscountValue: v.AmountOff,
		MaxDiscount:   v.MaxDiscount,
		MinSpend:      v.MinSpend,
		PerUserLimit:  int32(v.PerUserLimit), //nolint:gosec // the service checks the range
		StartsAt:      v.StartsAt,
		EndsAt:        v.EndsAt,
	}
	if v.PercentOff > 0 {
		params.DiscountType, params.DiscountValue = typePercent, int64(v.PercentOff)
	}

	if v.UsageLimit != nil {
		params.UsageLimit = new(int32(*v.UsageLimit)) //nolint:gosec // the service checks the range
	}

	row, err := r.queries.WithTx(tx).InsertVoucher(ctx, params)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.ConstraintName == "vouchers_code_key" {
		return Voucher{}, ErrCodeTaken
	}
	if err != nil {
		return Voucher{}, fmt.Errorf("insert voucher: %w", err)
	}

	return toVoucher(row), nil
}

// List returns the vouchers of a store, or of the platform for nil. beforeID is
// the last voucher of the previous page, or nil.
func (r *Repository) List(ctx context.Context, storeID, beforeID *uuid.UUID, limit int) ([]Voucher, error) {
	rows, err := r.queries.ListVouchers(ctx, db.ListVouchersParams{
		StoreID:  storeID,
		BeforeID: beforeID,
		MaxRows:  int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list vouchers: %w", err)
	}

	list := make([]Voucher, len(rows))
	for i, row := range rows {
		list[i] = toVoucher(row)
	}

	return list, nil
}

// End returns the voucher before and after, which are the same when it is already
// over. It returns ErrVoucherNotFound unless the voucher is of this store, or of
// the platform for nil.
func (r *Repository) End(ctx context.Context, tx pgx.Tx, storeID *uuid.UUID, id uuid.UUID) (Voucher, Voucher, error) {
	q := r.queries.WithTx(tx)
	row, err := q.LockVoucherOf(ctx, db.LockVoucherOfParams{ID: id, StoreID: storeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Voucher{}, Voucher{}, ErrVoucherNotFound
	}
	if err != nil {
		return Voucher{}, Voucher{}, fmt.Errorf("lock voucher: %w", err)
	}

	before := toVoucher(row)
	row, err = q.EndVoucher(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return before, before, nil
	}
	if err != nil {
		return Voucher{}, Voucher{}, fmt.Errorf("end voucher: %w", err)
	}

	return before, toVoucher(row), nil
}

// Lock makes other checkouts with this voucher wait until the transaction ends.
func (r *Repository) Lock(ctx context.Context, tx pgx.Tx, code string) error {
	if err := r.queries.WithTx(tx).LockVoucher(ctx, code); err != nil {
		return fmt.Errorf("lock voucher: %w", err)
	}

	return nil
}

// Usage returns false when there is no such voucher.
func (r *Repository) Usage(ctx context.Context, tx pgx.Tx, userID uuid.UUID, code string) (Usage, bool, error) {
	row, err := r.queries.WithTx(tx).GetVoucherForUse(ctx, db.GetVoucherForUseParams{UserID: userID, Code: code})
	if errors.Is(err, pgx.ErrNoRows) {
		return Usage{}, false, nil
	}
	if err != nil {
		return Usage{}, false, fmt.Errorf("get voucher: %w", err)
	}

	return Usage{
		Voucher:    toVoucher(row.Voucher),
		IsEarly:    row.IsEarly,
		IsOver:     row.IsOver,
		UsedByUser: int(row.UsedByUser),
	}, true, nil
}

func (r *Repository) Redeem(ctx context.Context, tx pgx.Tx, d Discount, checkoutID, userID uuid.UUID) error {
	err := r.queries.WithTx(tx).RedeemVoucher(ctx, db.RedeemVoucherParams{
		VoucherID:  d.VoucherID,
		CheckoutID: checkoutID,
		UserID:     userID,
		Amount:     d.Total(),
	})
	if err != nil {
		return fmt.Errorf("redeem voucher: %w", err)
	}

	return nil
}

func (r *Repository) Return(ctx context.Context, tx pgx.Tx, checkoutID uuid.UUID) error {
	if err := r.queries.WithTx(tx).ReturnVoucher(ctx, checkoutID); err != nil {
		return fmt.Errorf("return voucher: %w", err)
	}

	return nil
}

func toVoucher(row db.Voucher) Voucher {
	v := Voucher{
		ID:      row.ID,
		StoreID: row.StoreID,
		Code:    row.Code,
		Terms: Terms{
			MaxDiscount:  row.MaxDiscount,
			MinSpend:     row.MinSpend,
			PerUserLimit: int(row.PerUserLimit),
			StartsAt:     row.StartsAt,
			EndsAt:       row.EndsAt,
		},
		UsedCount: int(row.UsedCount),
	}
	if row.DiscountType == typePercent {
		v.PercentOff = int(row.DiscountValue)
	} else {
		v.AmountOff = row.DiscountValue
	}

	if row.UsageLimit != nil {
		v.UsageLimit = new(int(*row.UsageLimit))
	}

	return v
}
