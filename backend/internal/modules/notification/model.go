package notification

import (
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

// ErrNotificationNotFound is also for notifications of other users.
var ErrNotificationNotFound = apperr.New("NOTIFICATION_NOT_FOUND", "This notification does not exist.")

type (
	Type    string
	Channel string
)

const (
	OrderUpdate Type = "order_update" // for buyers
	StoreOrder  Type = "store_order"  // for the people of a store
	LowStock    Type = "low_stock"    // for the people of a store
	AgentDraft  Type = "agent_draft"  // for buyers with an assistant

	InApp Channel = "in_app"
	Email Channel = "email"
)

var (
	types    = []Type{OrderUpdate, StoreOrder, LowStock, AgentDraft}
	channels = []Channel{InApp, Email}
)

// topicEmail asks for one email to one user, so that a mail server that fails
// does not repeat what others got already.
const topicEmail = "notification.email_requested"

type (
	// Data is what a notification is about, for the client to open.
	Data struct {
		OrderID    *uuid.UUID `json:"orderId,omitempty"`
		CheckoutID *uuid.UUID `json:"checkoutId,omitempty"`
		StoreID    *uuid.UUID `json:"storeId,omitempty"` // only for the people of a store
		VariantID  *uuid.UUID `json:"variantId,omitempty"`
	}

	Notification struct {
		ID        uuid.UUID
		Type      Type
		Title     string
		Data      Data
		IsRead    bool
		CreatedAt time.Time
	}

	Filter struct {
		OnlyUnread bool
		BeforeID   *uuid.UUID // the last one of the previous page
	}

	Preference struct {
		Type    Type
		Channel Channel
		Enabled bool
	}

	// message is one notification for several users.
	message struct {
		To    []uuid.UUID
		Type  Type
		Title string
		Data  Data
		Path  string // of the web page about it
	}

	emailRequested struct {
		UserID uuid.UUID `json:"userId"`
		Type   Type      `json:"type"`
		Title  string    `json:"title"`
		Path   string    `json:"path"`
	}

	recipient struct{ Email, FullName string }

	orderNews struct {
		ID        uuid.UUID
		Number    string
		StoreID   uuid.UUID
		StoreName string
		BuyerID   uuid.UUID
	}

	variantNews struct {
		SKU         string
		ProductName string
		StoreID     uuid.UUID
	}
)
