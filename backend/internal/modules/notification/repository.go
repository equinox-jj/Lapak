package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

type Repository struct {
	pool    *pgxpool.Pool
	queries *db.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool, queries: db.New(pool)}
}

// Insert leaves out users who turned this type off in the app.
func (r *Repository) Insert(ctx context.Context, tx pgx.Tx, m message) error {
	data, err := json.Marshal(m.Data)
	if err != nil {
		return fmt.Errorf("encode notification data: %w", err)
	}

	err = r.queries.WithTx(tx).InsertNotifications(ctx, db.InsertNotificationsParams{
		Type:    string(m.Type),
		Title:   m.Title,
		Data:    data,
		UserIds: m.To,
	})
	if err != nil {
		return fmt.Errorf("insert notifications: %w", err)
	}

	return nil
}

func (r *Repository) List(ctx context.Context, userID uuid.UUID, f Filter, limit int) ([]Notification, error) {
	rows, err := r.queries.ListNotifications(ctx, db.ListNotificationsParams{
		UserID:     userID,
		OnlyUnread: f.OnlyUnread,
		BeforeID:   f.BeforeID,
		MaxRows:    int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list notifications: %w", err)
	}

	list := make([]Notification, len(rows))
	for i, row := range rows {
		list[i] = Notification{
			ID:        row.ID,
			Type:      Type(row.Type),
			Title:     row.Title,
			IsRead:    row.ReadAt != nil,
			CreatedAt: row.CreatedAt,
		}
		if err := json.Unmarshal(row.Data, &list[i].Data); err != nil {
			return nil, fmt.Errorf("decode data of notification %s: %w", row.ID, err)
		}
	}

	return list, nil
}

func (r *Repository) Read(ctx context.Context, userID, id uuid.UUID) error {
	n, err := r.queries.ReadNotification(ctx, db.ReadNotificationParams{ID: id, UserID: userID})
	if err != nil {
		return fmt.Errorf("read notification: %w", err)
	}

	if n == 0 {
		return ErrNotificationNotFound
	}

	return nil
}

// Preferences returns only those that the user changed.
func (r *Repository) Preferences(ctx context.Context, userID uuid.UUID) ([]Preference, error) {
	rows, err := r.queries.ListNotificationPreferences(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list notification preferences: %w", err)
	}

	list := make([]Preference, len(rows))
	for i, row := range rows {
		list[i] = Preference{Type: Type(row.Type), Channel: Channel(row.Channel), Enabled: row.Enabled}
	}

	return list, nil
}

func (r *Repository) SetPreference(ctx context.Context, userID uuid.UUID, p Preference) error {
	err := r.queries.SetNotificationPreference(ctx, db.SetNotificationPreferenceParams{
		UserID:  userID,
		Type:    string(p.Type),
		Channel: string(p.Channel),
		Enabled: p.Enabled,
	})
	if err != nil {
		return fmt.Errorf("set notification preference: %w", err)
	}

	return nil
}

// EmailRecipient reports false when the user should not get this type by email.
func (r *Repository) EmailRecipient(ctx context.Context, userID uuid.UUID, t Type) (recipient, bool, error) {
	row, err := r.queries.GetEmailRecipient(ctx, db.GetEmailRecipientParams{UserID: userID, Type: string(t)})
	if errors.Is(err, pgx.ErrNoRows) {
		return recipient{}, false, nil
	}
	if err != nil {
		return recipient{}, false, fmt.Errorf("get email recipient: %w", err)
	}

	return recipient(row), true, nil
}

// SetPhone replaces the token that the session had.
func (r *Repository) SetPhone(ctx context.Context, p Phone) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		q := r.queries.WithTx(tx)
		err := q.ForgetPushToken(ctx, db.ForgetPushTokenParams{Token: p.Token, SessionID: p.SessionID})
		if err != nil {
			return fmt.Errorf("forget push token: %w", err)
		}

		err = q.SetPushToken(ctx, db.SetPushTokenParams{
			SessionID: p.SessionID,
			Token:     p.Token,
			Platform:  p.Platform,
		})
		if err != nil {
			return fmt.Errorf("set push token: %w", err)
		}

		return nil
	})
}

// PushSessions returns the sessions of the phones that these users are signed in on.
func (r *Repository) PushSessions(ctx context.Context, tx pgx.Tx, userIDs []uuid.UUID) ([]uuid.UUID, error) {
	ids, err := r.queries.WithTx(tx).ListPushSessions(ctx, userIDs)
	if err != nil {
		return nil, fmt.Errorf("list push sessions: %w", err)
	}

	return ids, nil
}

// PushToken reports false when the phone should not get this type by push.
func (r *Repository) PushToken(ctx context.Context, sessionID uuid.UUID, t Type) (string, bool, error) {
	token, err := r.queries.GetPushToken(ctx, db.GetPushTokenParams{SessionID: sessionID, Type: string(t)})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("get push token: %w", err)
	}

	return token, true, nil
}

func (r *Repository) DeletePushToken(ctx context.Context, token string) error {
	if err := r.queries.DeletePushToken(ctx, token); err != nil {
		return fmt.Errorf("delete push token: %w", err)
	}

	return nil
}

func (r *Repository) StoreMembers(
	ctx context.Context,
	tx pgx.Tx,
	storeID uuid.UUID,
	permission string,
) ([]uuid.UUID, error) {
	ids, err := r.queries.WithTx(tx).ListStoreMembers(ctx, db.ListStoreMembersParams{
		StoreID:    storeID,
		Permission: permission,
	})
	if err != nil {
		return nil, fmt.Errorf("list store members: %w", err)
	}

	return ids, nil
}

func (r *Repository) Order(ctx context.Context, tx pgx.Tx, id uuid.UUID) (orderNews, error) {
	row, err := r.queries.WithTx(tx).GetOrderNews(ctx, id)
	if err != nil {
		return orderNews{}, fmt.Errorf("get order %s: %w", id, err)
	}

	return orderNews{
		ID:        id,
		Number:    row.OrderNumber,
		StoreID:   row.StoreID,
		StoreName: row.StoreName,
		BuyerID:   row.UserID,
	}, nil
}

// CheckoutOrders leaves out the buyer and the names of the stores.
func (r *Repository) CheckoutOrders(ctx context.Context, tx pgx.Tx, checkoutID uuid.UUID) ([]orderNews, error) {
	rows, err := r.queries.WithTx(tx).ListCheckoutNews(ctx, checkoutID)
	if err != nil {
		return nil, fmt.Errorf("list orders of checkout %s: %w", checkoutID, err)
	}

	list := make([]orderNews, len(rows))
	for i, row := range rows {
		list[i] = orderNews{ID: row.ID, Number: row.OrderNumber, StoreID: row.StoreID}
	}

	return list, nil
}

func (r *Repository) Variant(ctx context.Context, tx pgx.Tx, id uuid.UUID) (variantNews, error) {
	row, err := r.queries.WithTx(tx).GetVariantNews(ctx, id)
	if err != nil {
		return variantNews{}, fmt.Errorf("get variant %s: %w", id, err)
	}

	return variantNews{SKU: row.Sku, ProductName: row.ProductName, StoreID: row.StoreID}, nil
}
