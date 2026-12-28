package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

func (r *Repository) LockUser(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if err := r.queries.WithTx(tx).LockUser(ctx, id); err != nil {
		return fmt.Errorf("lock user: %w", err)
	}

	return nil
}

func (r *Repository) Addresses(ctx context.Context, userID uuid.UUID) ([]Address, error) {
	return listAddresses(ctx, r.queries, userID)
}

func (r *Repository) AddressesTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID) ([]Address, error) {
	return listAddresses(ctx, r.queries.WithTx(tx), userID)
}

func listAddresses(ctx context.Context, q *db.Queries, userID uuid.UUID) ([]Address, error) {
	rows, err := q.ListAddresses(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list addresses: %w", err)
	}

	addresses := make([]Address, len(rows))
	for i, row := range rows {
		addresses[i] = toAddress(row)
	}

	return addresses, nil
}

// Address returns ErrAddressNotFound unless the user has this address.
func (r *Repository) Address(ctx context.Context, tx pgx.Tx, userID, id uuid.UUID) (Address, error) {
	row, err := r.queries.WithTx(tx).GetAddress(ctx, db.GetAddressParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Address{}, ErrAddressNotFound
	}
	if err != nil {
		return Address{}, fmt.Errorf("get address: %w", err)
	}

	return toAddress(row), nil
}

func (r *Repository) ClearDefaultAddress(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	if err := r.queries.WithTx(tx).ClearDefaultAddress(ctx, userID); err != nil {
		return fmt.Errorf("clear default address: %w", err)
	}

	return nil
}

func (r *Repository) InsertAddress(ctx context.Context, tx pgx.Tx, userID uuid.UUID, a Address) (Address, error) {
	row, err := r.queries.WithTx(tx).InsertAddress(ctx, db.InsertAddressParams{
		UserID:        userID,
		Label:         optional(a.Label),
		RecipientName: a.RecipientName,
		Phone:         a.Phone,
		Line1:         a.Line1,
		City:          a.City,
		Province:      a.Province,
		PostalCode:    a.PostalCode,
		IsDefault:     a.IsDefault,
	})
	if err != nil {
		return Address{}, fmt.Errorf("insert address: %w", err)
	}

	return toAddress(row), nil
}

func (r *Repository) UpdateAddress(ctx context.Context, tx pgx.Tx, userID uuid.UUID, a Address) (Address, error) {
	row, err := r.queries.WithTx(tx).UpdateAddress(ctx, db.UpdateAddressParams{
		ID:            a.ID,
		UserID:        userID,
		Label:         optional(a.Label),
		RecipientName: a.RecipientName,
		Phone:         a.Phone,
		Line1:         a.Line1,
		City:          a.City,
		Province:      a.Province,
		PostalCode:    a.PostalCode,
		IsDefault:     a.IsDefault,
	})
	if errors.Is(err, pgx.ErrNoRows) { // deleted since it was read
		return Address{}, ErrAddressNotFound
	}
	if err != nil {
		return Address{}, fmt.Errorf("update address: %w", err)
	}

	return toAddress(row), nil
}

func (r *Repository) DeleteAddress(ctx context.Context, userID, id uuid.UUID) error {
	n, err := r.queries.DeleteAddress(ctx, db.DeleteAddressParams{ID: id, UserID: userID})
	if err != nil {
		return fmt.Errorf("delete address: %w", err)
	}

	if n == 0 {
		return ErrAddressNotFound
	}

	return nil
}

func toAddress(row db.Address) Address {
	return Address{
		ID:            row.ID,
		Label:         deref(row.Label),
		RecipientName: row.RecipientName,
		Phone:         row.Phone,
		Line1:         row.Line1,
		City:          row.City,
		Province:      row.Province,
		PostalCode:    row.PostalCode,
		IsDefault:     row.IsDefault,
	}
}
