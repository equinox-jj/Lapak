package voucher

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/money"
	"github.com/equinox-jj/Lapak/backend/internal/platform/audit"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const maxUses = 1_000_000_000

var codePattern = regexp.MustCompile(`^[A-Z0-9_-]{3,20}$`)

type Service struct {
	pool *pgxpool.Pool
	repo *Repository
}

func NewService(pool *pgxpool.Pool, repo *Repository) *Service {
	return &Service{pool: pool, repo: repo}
}

// CreateForStore adds a voucher that is only for items of this store.
func (s *Service) CreateForStore(ctx context.Context, storeID uuid.UUID, in Input) (Voucher, error) {
	return s.create(ctx, &storeID, in, func(pgx.Tx, Voucher) error { return nil })
}

// CreateForPlatform adds a voucher for items of every store.
func (s *Service) CreateForPlatform(ctx context.Context, actorID uuid.UUID, in Input) (Voucher, error) {
	return s.create(ctx, nil, in, func(tx pgx.Tx, v Voucher) error {
		return audit.Write(ctx, tx, audit.Entry{
			ActorID:    &actorID,
			Action:     "voucher.create",
			EntityType: "voucher",
			EntityID:   v.ID.String(),
			After:      auditFields(v),
		})
	})
}

func (s *Service) create(
	ctx context.Context,
	storeID *uuid.UUID,
	in Input,
	record func(tx pgx.Tx, v Voucher) error,
) (Voucher, error) {
	v := Voucher{StoreID: storeID, Code: strings.ToUpper(strings.TrimSpace(in.Code))}

	var err error
	if v.Terms, err = in.check(v.Code, time.Now()); err != nil {
		return Voucher{}, err
	}

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if v, err = s.repo.Insert(ctx, tx, v); err != nil {
			return err
		}

		return record(tx, v)
	})
	if err != nil {
		return Voucher{}, err
	}

	return v, nil
}

// List returns one page of the vouchers of a store, or of the platform for nil,
// and whether there is more.
func (s *Service) List(ctx context.Context, storeID, beforeID *uuid.UUID, limit int) ([]Voucher, bool, error) {
	list, err := s.repo.List(ctx, storeID, beforeID, limit+1)
	if err != nil {
		return nil, false, err
	}

	if len(list) > limit {
		return list[:limit], true, nil
	}

	return list, false, nil
}

// EndForStore ends a voucher of this store now. Checkouts that used it keep their
// discount. Nothing changes when it is already over.
func (s *Service) EndForStore(ctx context.Context, storeID, id uuid.UUID) (Voucher, error) {
	return s.end(ctx, &storeID, id, func(pgx.Tx, Voucher, Voucher) error { return nil })
}

// EndForPlatform is EndForStore for a voucher of the platform.
func (s *Service) EndForPlatform(ctx context.Context, actorID, id uuid.UUID) (Voucher, error) {
	return s.end(ctx, nil, id, func(tx pgx.Tx, before, after Voucher) error {
		if after.EndsAt.Equal(before.EndsAt) {
			return nil
		}

		return audit.Write(ctx, tx, audit.Entry{
			ActorID:    &actorID,
			Action:     "voucher.end",
			EntityType: "voucher",
			EntityID:   id.String(),
			Before:     auditFields(before),
			After:      auditFields(after),
		})
	})
}

func (s *Service) end(
	ctx context.Context,
	storeID *uuid.UUID,
	id uuid.UUID,
	record func(tx pgx.Tx, before, after Voucher) error,
) (Voucher, error) {
	var after Voucher
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var (
			before Voucher
			err    error
		)

		if before, after, err = s.repo.End(ctx, tx, storeID, id); err != nil {
			return err
		}

		return record(tx, before, after)
	})
	if err != nil {
		return Voucher{}, err
	}

	return after, nil
}

// Quote returns what the voucher takes off now. It holds nothing, so the voucher
// can be used up before the user orders.
func (s *Service) Quote(
	ctx context.Context,
	tx pgx.Tx,
	userID uuid.UUID,
	code string,
	spending []Spending,
) (Discount, error) {
	usage, found, err := s.repo.Usage(ctx, tx, userID, code)
	if err != nil {
		return Discount{}, err
	}

	if !found {
		return Discount{}, invalid("This voucher does not exist.")
	}

	return usage.discount(spending)
}

// LockAndQuote is Quote, and makes other checkouts with this voucher wait, so
// that the limits still hold when Redeem follows (BR-PRC-7).
func (s *Service) LockAndQuote(
	ctx context.Context,
	tx pgx.Tx,
	userID uuid.UUID,
	code string,
	spending []Spending,
) (Discount, error) {
	// Counting comes in a later statement, which sees what the others did.
	if err := s.repo.Lock(ctx, tx, code); err != nil {
		return Discount{}, err
	}

	return s.Quote(ctx, tx, userID, code, spending)
}

// Redeem counts one use. The discount must come from LockAndQuote in the same
// transaction.
func (s *Service) Redeem(ctx context.Context, tx pgx.Tx, d Discount, checkoutID, userID uuid.UUID) error {
	return s.repo.Redeem(ctx, tx, d, checkoutID, userID)
}

// Return gives back the use of a checkout that ended unpaid (BR-PRC-8). It does
// nothing when the checkout had no voucher.
func (s *Service) Return(ctx context.Context, tx pgx.Tx, checkoutID uuid.UUID) error {
	return s.repo.Return(ctx, tx, checkoutID)
}

// discount returns VOUCHER_INVALID with the reason when the voucher cannot be used.
func (u Usage) discount(spending []Spending) (Discount, error) {
	switch {
	case u.IsEarly:
		return Discount{}, invalid("This voucher is not valid yet.")
	case u.IsOver:
		return Discount{}, invalid("This voucher has expired.")
	case u.UsageLimit != nil && u.UsedCount >= *u.UsageLimit:
		return Discount{}, invalid("This voucher is used up.")
	case u.UsedByUser >= u.PerUserLimit:
		return Discount{}, invalid("You cannot use this voucher again.")
	}

	var (
		eligible  = make([]int64, len(spending))
		sum       int64
		hasItems  bool
		isOfStore = u.StoreID != nil
	)

	for i, s := range spending {
		if !isOfStore || s.StoreID == *u.StoreID {
			eligible[i] = s.Subtotal
			sum += s.Subtotal
			hasItems = true
		}
	}

	if !hasItems {
		return Discount{}, invalid("This voucher is for items of another store.")
	}

	if sum < u.MinSpend {
		reason := "This voucher needs at least Rp" + strconv.FormatInt(u.MinSpend, 10) + " of items"
		if isOfStore {
			reason += " of its store"
		}

		return Discount{}, invalid(reason + ".")
	}

	total := u.off(sum)
	if total == 0 {
		return Discount{}, invalid("These items cost too little for this voucher.")
	}

	return Discount{VoucherID: u.ID, Amounts: split(total, eligible)}, nil
}

// check returns the terms, or everything that is wrong with the input.
func (in Input) check(code string, now time.Time) (Terms, error) {
	// The database has no smaller unit, and refuses an end that equals the start.
	in.StartsAt, in.EndsAt = in.StartsAt.Truncate(time.Microsecond), in.EndsAt.Truncate(time.Microsecond)

	var (
		v validate.Fields
		t = Terms{PerUserLimit: 1, StartsAt: in.StartsAt, EndsAt: in.EndsAt}
	)

	if !codePattern.MatchString(code) {
		v.Add(apperr.Field{
			Name:    "code",
			Code:    "INVALID_FORMAT",
			Message: "Must be 3 to 20 letters, digits, - or _.",
		})
	}

	switch {
	case (in.PercentOff == nil) == (in.AmountOff == nil):
		v.Add(apperr.Field{
			Name:    "percentOff",
			Code:    "INVALID_FORMAT",
			Message: "Give either percentOff or amountOff.",
		})
	case in.PercentOff != nil:
		t.PercentOff = count(&v, "percentOff", in.PercentOff, 100)
	default:
		t.AmountOff = positive(&v, "amountOff", *in.AmountOff)
	}

	if in.MaxDiscount != nil {
		t.MaxDiscount = new(positive(&v, "maxDiscount", *in.MaxDiscount))
	}

	if in.MinSpend != nil {
		t.MinSpend = in.MinSpend.Check(&v, "minSpend")
	}

	if in.UsageLimit != nil {
		t.UsageLimit = new(count(&v, "usageLimit", in.UsageLimit, maxUses))
	}

	if in.PerUserLimit != nil {
		t.PerUserLimit = count(&v, "perUserLimit", in.PerUserLimit, maxUses)
	}

	checkPeriod(&v, in.StartsAt, in.EndsAt, now)
	return t, v.Err()
}

func checkPeriod(v *validate.Fields, startsAt, endsAt, now time.Time) {
	if startsAt.IsZero() {
		v.Add(apperr.Field{Name: "startsAt", Code: "REQUIRED", Message: "This field is required."})
	}

	switch {
	case endsAt.IsZero():
		v.Add(apperr.Field{Name: "endsAt", Code: "REQUIRED", Message: "This field is required."})
	case !endsAt.After(startsAt):
		v.Add(apperr.Field{Name: "endsAt", Code: "OUT_OF_RANGE", Message: "Must be after the start."})
	case !endsAt.After(now):
		v.Add(apperr.Field{Name: "endsAt", Code: "OUT_OF_RANGE", Message: "Must be in the future."})
	}
}

func count(v *validate.Fields, name string, value *int, highest int) int {
	if *value < 1 || *value > highest {
		v.Add(apperr.Field{
			Name:    name,
			Code:    "OUT_OF_RANGE",
			Message: "Must be from 1 to " + strconv.Itoa(highest) + ".",
		})
	}

	return *value
}

func positive(v *validate.Fields, name string, in money.Input) int64 {
	if in.Amount != "" && strings.Trim(in.Amount, "0") == "" {
		v.Add(apperr.Field{Name: name + ".amount", Code: "OUT_OF_RANGE", Message: "Must be more than 0."})
	}

	return in.Check(v, name)
}

func auditFields(v Voucher) map[string]any {
	fields := map[string]any{
		"code":         v.Code,
		"minSpend":     v.MinSpend,
		"perUserLimit": v.PerUserLimit,
		"startsAt":     v.StartsAt,
		"endsAt":       v.EndsAt,
	}
	if v.PercentOff > 0 {
		fields["percentOff"] = v.PercentOff
	} else {
		fields["amountOff"] = v.AmountOff
	}

	if v.MaxDiscount != nil {
		fields["maxDiscount"] = *v.MaxDiscount
	}

	if v.UsageLimit != nil {
		fields["usageLimit"] = *v.UsageLimit
	}

	return fields
}
