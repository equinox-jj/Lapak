package admin

import (
	"time"

	"github.com/google/uuid"
)

type (
	AuditLog struct {
		ID         int64
		ActorID    *uuid.UUID // nil when the system acted
		ActorName  string
		Action     string
		EntityType string
		EntityID   string
		Changes    []byte // JSON written by platform/audit
		CreatedAt  time.Time
	}

	// AuditFilter holds nil for filters that are not used.
	AuditFilter struct {
		ActorID    *uuid.UUID
		EntityType *string
		EntityID   *string
		BeforeID   *int64 // the last ID of the previous page
	}
)
