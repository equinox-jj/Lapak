package voucher

import (
	"math/bits"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/money"
)

var (
	ErrCodeTaken       = apperr.New("CONFLICT", "Another voucher has this code.")
	ErrVoucherNotFound = apperr.New("VOUCHER_NOT_FOUND", "This voucher does not exist.")
)

// invalid is why a buyer cannot use a voucher.
func invalid(reason string) error { return apperr.New("VOUCHER_INVALID", reason) }

type (
	Voucher struct {
		ID      uuid.UUID
		StoreID *uuid.UUID // nil for the platform
		Code    string
		Terms
		UsedCount int
	}

	// Terms are the rules of a voucher. All amounts are rupiah.
	Terms struct {
		PercentOff   int   // 0 when it takes off an amount
		AmountOff    int64 // 0 when it takes off a percentage
		MaxDiscount  *int64
		MinSpend     int64
		UsageLimit   *int
		PerUserLimit int
		StartsAt     time.Time
		EndsAt       time.Time
	}

	// Input is a new voucher as the client wrote it. Nil fields were left out.
	Input struct {
		Code         string
		PercentOff   *int
		AmountOff    *money.Input
		MaxDiscount  *money.Input
		MinSpend     *money.Input
		UsageLimit   *int
		PerUserLimit *int
		StartsAt     time.Time
		EndsAt       time.Time
	}

	// Usage is what decides whether a user can use a voucher now.
	Usage struct {
		Voucher
		IsEarly    bool
		IsOver     bool
		UsedByUser int
	}

	// Spending is what a checkout has of one store, without shipping.
	Spending struct {
		StoreID  uuid.UUID
		Subtotal int64
	}

	// Discount is what a voucher takes off a checkout.
	Discount struct {
		VoucherID uuid.UUID
		Amounts   []int64 // one for each Spending
	}
)

func (d Discount) Total() int64 {
	var sum int64
	for _, amount := range d.Amounts {
		sum += amount
	}

	return sum
}

// off returns the discount on this amount, which it never exceeds (BR-PRC-5).
func (t Terms) off(eligible int64) int64 {
	discount := t.AmountOff
	if t.PercentOff > 0 {
		discount = mulDiv(eligible, int64(t.PercentOff), 100)
	}

	if t.MaxDiscount != nil {
		discount = min(discount, *t.MaxDiscount)
	}

	return min(discount, eligible)
}

// split divides a discount in proportion to the subtotals and rounds down. The
// leftover rupiah go to the largest one (BR-PRC-6), and to the next when they
// would make a discount exceed its subtotal. The total must not exceed their sum.
func split(total int64, subtotals []int64) []int64 {
	var sum int64
	for _, s := range subtotals {
		sum += s
	}

	shares := make([]int64, len(subtotals))
	if sum == 0 {
		return shares
	}

	left := total
	order := make([]int, len(subtotals)) // largest first
	for i, s := range subtotals {
		shares[i] = mulDiv(total, s, sum)
		left -= shares[i]
		order[i] = i
	}

	slices.SortStableFunc(order, func(a, b int) int {
		switch {
		case subtotals[a] > subtotals[b]:
			return -1
		case subtotals[a] < subtotals[b]:
			return 1
		default:
			return 0
		}
	})

	for _, i := range order {
		extra := min(left, subtotals[i]-shares[i])
		shares[i] += extra
		left -= extra
	}

	return shares
}

// mulDiv returns a*b/c rounded down, also when a*b does not fit in an int64.
// Nothing may be negative, and the result must fit.
//
//nolint:gosec // see above
func mulDiv(a, b, c int64) int64 {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	quotient, _ := bits.Div64(hi, lo, uint64(c))
	return int64(quotient)
}
