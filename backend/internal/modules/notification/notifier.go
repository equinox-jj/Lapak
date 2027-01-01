package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/modules/checkout"
	"github.com/equinox-jj/Lapak/backend/internal/modules/inventory"
	"github.com/equinox-jj/Lapak/backend/internal/modules/order"
	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/mailer"
	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
	"github.com/equinox-jj/Lapak/backend/internal/platform/push"
)

// maxAge is when an event is no longer news. It also covers those that waited in
// the outbox before this module existed.
const maxAge = 24 * time.Hour

// Permissions of the people of a store who get its notifications.
const (
	canFulfil    = "order:fulfill"
	canEditStock = "inventory:write"
)

type notifier struct {
	pool   *pgxpool.Pool
	repo   *Repository
	mailer *mailer.Mailer
	push   *push.Sender
	webURL string
}

func newNotifier(
	pool *pgxpool.Pool,
	repo *Repository,
	m *mailer.Mailer,
	p *push.Sender,
	cfg config.Config,
) *notifier {
	return &notifier{pool: pool, repo: repo, mailer: m, push: p, webURL: strings.TrimSuffix(cfg.WebURL, "/")}
}

// handle decodes an event, asks compose who should know what, and saves that
// together with the end of the event. A repeated delivery notifies nobody.
func handle[T any](
	n *notifier,
	topic string,
	compose func(ctx context.Context, tx pgx.Tx, event T) ([]message, error),
) outbox.Handler {
	return outbox.Handler{Topic: topic, Handle: func(ctx context.Context, e outbox.Event) error {
		if time.Since(e.CreatedAt) > maxAge {
			slog.InfoContext(ctx, "event is too old to notify about", "topic", topic, "eventId", e.ID)
			return nil
		}

		var event T
		if err := json.Unmarshal(e.Payload, &event); err != nil {
			return fmt.Errorf("decode %s event: %w", topic, err)
		}

		return pgx.BeginFunc(ctx, n.pool, func(tx pgx.Tx) error {
			if first, err := outbox.Finish(ctx, tx, e); err != nil || !first {
				return err
			}

			messages, err := compose(ctx, tx, event)
			if err != nil {
				return err
			}

			for _, m := range messages {
				if err := n.save(ctx, tx, m); err != nil {
					return err
				}
			}

			return nil
		})
	}}
}

func (n *notifier) save(ctx context.Context, tx pgx.Tx, m message) error {
	if err := n.repo.Insert(ctx, tx, m); err != nil {
		return err
	}

	for _, userID := range m.To {
		err := outbox.Write(ctx, tx, topicEmail, emailRequested{
			UserID: userID,
			Type:   m.Type,
			Title:  m.Title,
			Path:   m.Path,
		})
		if err != nil {
			return err
		}
	}

	if !n.push.Enabled() {
		return nil
	}

	sessions, err := n.repo.PushSessions(ctx, tx, m.To)
	if err != nil {
		return err
	}

	for _, id := range sessions {
		err := outbox.Write(ctx, tx, topicPush, pushRequested{
			SessionID: id,
			Type:      m.Type,
			Title:     m.Title,
			Data:      m.Data,
		})
		if err != nil {
			return err
		}
	}

	return nil
}

func newPaidHandler(n *notifier) outbox.Handler {
	return handle(n, checkout.TopicPaid, func(
		ctx context.Context,
		tx pgx.Tx,
		event checkout.Event,
	) ([]message, error) {
		orders, err := n.repo.CheckoutOrders(ctx, tx, event.CheckoutID)
		if err != nil {
			return nil, err
		}

		messages := []message{{
			To:    []uuid.UUID{event.UserID},
			Type:  OrderUpdate,
			Title: "Your payment arrived.",
			Data:  Data{CheckoutID: &event.CheckoutID},
			Path:  "/orders",
		}}
		for _, o := range orders {
			m, err := n.toStore(ctx, tx, o, "New order "+o.Number+".")
			if err != nil {
				return nil, err
			}

			messages = append(messages, m)
		}

		return messages, nil
	})
}

func newExpiredHandler(n *notifier) outbox.Handler {
	return handle(n, checkout.TopicExpired, func(
		_ context.Context,
		_ pgx.Tx,
		event checkout.Event,
	) ([]message, error) {
		return []message{{
			To:    []uuid.UUID{event.UserID},
			Type:  OrderUpdate,
			Title: "Your checkout expired because it was not paid in time.",
			Data:  Data{CheckoutID: &event.CheckoutID},
			Path:  "/checkout/" + event.CheckoutID.String(),
		}}, nil
	})
}

func newDraftedHandler(n *notifier) outbox.Handler {
	return handle(n, checkout.TopicDrafted, func(
		_ context.Context,
		_ pgx.Tx,
		event checkout.Event,
	) ([]message, error) {
		return []message{{
			To:    []uuid.UUID{event.UserID},
			Type:  AgentDraft,
			Title: "Your assistant prepared a checkout. Review it to order.",
			Data:  Data{CheckoutID: &event.CheckoutID},
			Path:  "/checkout/" + event.CheckoutID.String() + "/review",
		}}, nil
	})
}

func newOrderHandler(n *notifier) outbox.Handler {
	return handle(n, order.TopicStatusChanged, func(
		ctx context.Context,
		tx pgx.Tx,
		event order.StatusChanged,
	) ([]message, error) {
		o, err := n.repo.Order(ctx, tx, event.OrderID)
		if err != nil {
			return nil, err
		}

		var m message
		switch event.Status {
		case order.Processing:
			m = toBuyer(o, o.StoreName+" is preparing your order "+o.Number+".")
		case order.Shipped:
			m = toBuyer(o, "Your order "+o.Number+" was shipped.")
		case order.Delivered:
			m = toBuyer(o, "Your order "+o.Number+" was delivered.")
		case order.Cancelled:
			if m, err = n.toStore(ctx, tx, o, "Order "+o.Number+" was cancelled. Do not ship it."); err != nil {
				return nil, err
			}
		default: // nobody needs to hear that an order completed
			return nil, nil
		}

		// People know what they did themselves.
		m.To = slices.DeleteFunc(m.To, func(id uuid.UUID) bool {
			return event.ChangedBy != nil && *event.ChangedBy == id
		})
		return []message{m}, nil
	})
}

func newLowStockHandler(n *notifier) outbox.Handler {
	return handle(n, inventory.TopicLowStock, func(
		ctx context.Context,
		tx pgx.Tx,
		event inventory.LowStock,
	) ([]message, error) {
		v, err := n.repo.Variant(ctx, tx, event.VariantID)
		if err != nil {
			return nil, err
		}

		to, err := n.repo.StoreMembers(ctx, tx, v.StoreID, canEditStock)
		if err != nil {
			return nil, err
		}

		return []message{{
			To:    to,
			Type:  LowStock,
			Title: fmt.Sprintf("Low stock: %d left of %s (%s).", event.Available, v.ProductName, v.SKU),
			Data:  Data{StoreID: &v.StoreID, VariantID: &event.VariantID},
			Path:  "/seller/stock",
		}}, nil
	})
}

func toBuyer(o orderNews, title string) message {
	return message{
		To:    []uuid.UUID{o.BuyerID},
		Type:  OrderUpdate,
		Title: title,
		Data:  Data{OrderID: &o.ID},
		Path:  "/orders/" + o.ID.String(),
	}
}

func (n *notifier) toStore(ctx context.Context, tx pgx.Tx, o orderNews, title string) (message, error) {
	to, err := n.repo.StoreMembers(ctx, tx, o.StoreID, canFulfil)
	if err != nil {
		return message{}, err
	}

	return message{
		To:    to,
		Type:  StoreOrder,
		Title: title,
		Data:  Data{OrderID: &o.ID, StoreID: &o.StoreID},
		Path:  "/seller/orders",
	}, nil
}

// newEmailHandler sends one email. When the worker dies right after sending, the
// user gets it twice.
func newEmailHandler(n *notifier) outbox.Handler {
	return outbox.Handler{Topic: topicEmail, Handle: func(ctx context.Context, e outbox.Event) error {
		var event emailRequested
		if err := json.Unmarshal(e.Payload, &event); err != nil {
			return fmt.Errorf("decode email request: %w", err)
		}

		to, ok, err := n.repo.EmailRecipient(ctx, event.UserID, event.Type)
		if err != nil || !ok {
			return err
		}

		return n.mailer.Send(ctx, mailer.Message{
			To:      to.Email,
			Subject: strings.TrimSuffix(event.Title, "."),
			Text: fmt.Sprintf(`Hi %s,

%s

%s

You can turn off these emails in your account settings.
`, to.FullName, event.Title, n.webURL+event.Path),
		})
	}}
}

// newPushHandler sends one push. Like an email, it can arrive twice.
func newPushHandler(n *notifier) outbox.Handler {
	return outbox.Handler{Topic: topicPush, Handle: func(ctx context.Context, e outbox.Event) error {
		// It can have waited while push was off.
		if !n.push.Enabled() || time.Since(e.CreatedAt) > maxAge {
			return nil
		}

		var event pushRequested
		if err := json.Unmarshal(e.Payload, &event); err != nil {
			return fmt.Errorf("decode push request: %w", err)
		}

		token, ok, err := n.repo.PushToken(ctx, event.SessionID, event.Type)
		if err != nil || !ok {
			return err
		}

		err = n.push.Send(ctx, push.Message{
			Token: token,
			Title: "Lapak",
			Body:  event.Title,
			Data:  event.Data.forPush(event.Type),
		})
		if errors.Is(err, push.ErrUnknownToken) {
			return n.repo.DeletePushToken(ctx, token)
		}

		return err
	}}
}

// forPush has the fields of a notification in the API, as Firebase allows only
// text.
func (d Data) forPush(t Type) map[string]string {
	fields := map[string]string{"type": string(t)}
	for name, id := range map[string]*uuid.UUID{
		"orderId":    d.OrderID,
		"checkoutId": d.CheckoutID,
		"storeId":    d.StoreID,
		"variantId":  d.VariantID,
	} {
		if id != nil {
			fields[name] = id.String()
		}
	}

	return fields
}
