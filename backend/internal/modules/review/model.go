package review

import (
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

var (
	// ErrItemNotFound is also for order items of other users.
	ErrItemNotFound = apperr.New("ORDER_ITEM_NOT_FOUND", "This order item does not exist.")

	// ErrReviewNotFound is also for reviews of products of other stores.
	ErrReviewNotFound = apperr.New("REVIEW_NOT_FOUND", "This review does not exist.")

	ErrAlreadyReviewed = apperr.New("CONFLICT", "This item already has a review.")
)

type (
	Review struct {
		ID          uuid.UUID
		Rating      int
		Comment     *string
		SellerReply *string
		CreatedAt   time.Time
	}

	// Published is a review as everyone sees it.
	Published struct {
		Review
		AuthorName string // full, so shorten it before showing it
	}

	// Input is what a buyer writes. The comment may be empty.
	Input struct {
		Rating  int
		Comment string
	}
)

// publicName turns "Budi Agus Santoso" into "Budi S.", because everyone can read
// reviews.
func publicName(full string) string {
	names := strings.Fields(full)
	if len(names) < 2 {
		return strings.Join(names, "")
	}

	initial := []rune(names[len(names)-1])[0]
	return names[0] + " " + string(initial) + "."
}
