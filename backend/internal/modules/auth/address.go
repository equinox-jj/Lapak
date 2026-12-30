package auth

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const (
	maxAddresses = 20
	maxLabelLen  = 50
	maxLine1Len  = 200
	maxRegionLen = 100 // city and province
)

var (
	ErrAddressNotFound  = apperr.New("ADDRESS_NOT_FOUND", "This address does not exist.")
	ErrTooManyAddresses = apperr.New("CONFLICT", "You can save up to 20 addresses. Delete one first.")

	// postalCode is Indonesian, the only country Lapak ships to.
	postalCode = regexp.MustCompile(`^[0-9]{5}$`)
)

type (
	Address struct {
		ID            uuid.UUID
		Label         string // may be empty
		RecipientName string
		Phone         string
		Line1         string
		City          string
		Province      string
		PostalCode    string
		IsDefault     bool
	}

	// AddressChanges holds nil for fields that were left out.
	AddressChanges struct {
		Label         *string
		RecipientName *string
		Phone         *string
		Line1         *string
		City          *string
		Province      *string
		PostalCode    *string
		IsDefault     *bool
	}
)

func (a *Address) apply(in AddressChanges) {
	for _, f := range []struct{ field, value *string }{
		{&a.Label, in.Label},
		{&a.RecipientName, in.RecipientName},
		{&a.Phone, in.Phone},
		{&a.Line1, in.Line1},
		{&a.City, in.City},
		{&a.Province, in.Province},
		{&a.PostalCode, in.PostalCode},
	} {
		if f.value != nil {
			*f.field = strings.TrimSpace(*f.value)
		}
	}

	a.Phone = cleanPhone(a.Phone)

	if in.IsDefault != nil {
		a.IsDefault = *in.IsDefault
	}
}

func (a *Address) validate() error {
	var v validate.Fields
	v.OptionalText("label", a.Label, maxLabelLen)
	v.Text("recipientName", a.RecipientName, maxNameLen)
	v.Phone("phone", a.Phone)
	v.Text("line1", a.Line1, maxLine1Len)
	v.Text("city", a.City, maxRegionLen)
	v.Text("province", a.Province, maxRegionLen)
	if !postalCode.MatchString(a.PostalCode) {
		v.Add(apperr.Field{Name: "postalCode", Code: "INVALID_FORMAT", Message: "Must be a postal code with 5 digits."})
	}

	return v.Err()
}

func (s *Service) Addresses(ctx context.Context, userID uuid.UUID) ([]Address, error) {
	return s.repo.Addresses(ctx, userID)
}

// Address is for other modules, in their transaction. It returns
// ErrAddressNotFound unless the user has this address.
func (s *Service) Address(ctx context.Context, tx pgx.Tx, userID, id uuid.UUID) (Address, error) {
	return s.repo.Address(ctx, tx, userID, id)
}

func (s *Service) CreateAddress(ctx context.Context, userID uuid.UUID, in AddressChanges) (Address, error) {
	var a Address
	a.apply(in)
	if err := a.validate(); err != nil {
		return Address{}, err
	}

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.repo.LockUser(ctx, tx, userID); err != nil {
			return err
		}

		existing, err := s.repo.AddressesTx(ctx, tx, userID)
		if err != nil {
			return err
		}

		if len(existing) >= maxAddresses {
			return ErrTooManyAddresses
		}

		if in.IsDefault == nil {
			a.IsDefault = !slices.ContainsFunc(existing, func(e Address) bool { return e.IsDefault })
		}
		if a.IsDefault {
			if err := s.repo.ClearDefaultAddress(ctx, tx, userID); err != nil {
				return err
			}
		}

		a, err = s.repo.InsertAddress(ctx, tx, userID, a)
		return err
	})
	if err != nil {
		return Address{}, err
	}

	return a, nil
}

func (s *Service) UpdateAddress(ctx context.Context, userID, id uuid.UUID, in AddressChanges) (Address, error) {
	var a Address
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.repo.LockUser(ctx, tx, userID); err != nil {
			return err
		}

		var err error
		if a, err = s.repo.Address(ctx, tx, userID, id); err != nil {
			return err
		}

		a.apply(in)
		if err := a.validate(); err != nil {
			return err
		}

		if a.IsDefault {
			if err := s.repo.ClearDefaultAddress(ctx, tx, userID); err != nil {
				return err
			}
		}

		a, err = s.repo.UpdateAddress(ctx, tx, userID, a)
		return err
	})
	if err != nil {
		return Address{}, err
	}

	return a, nil
}

func (s *Service) DeleteAddress(ctx context.Context, userID, id uuid.UUID) error {
	return s.repo.DeleteAddress(ctx, userID, id)
}
