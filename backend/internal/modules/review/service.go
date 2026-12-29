package review

import (
	"context"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const maxTextLen = 2000

type (
	// Products is the part of the catalog module that reviews need.
	Products interface {
		VisibleProductID(ctx context.Context, slug string) (uuid.UUID, error)
	}

	// Orders is the part of the order module that reviews need.
	Orders interface {
		// ReceivedItem returns the product of an order item, or an error unless the
		// user bought and received it.
		ReceivedItem(ctx context.Context, userID, itemID uuid.UUID) (uuid.UUID, error)
	}

	Service struct {
		repo     *Repository
		products Products
		orders   Orders
	}
)

func NewService(repo *Repository, products Products, orders Orders) *Service {
	return &Service{repo: repo, products: products, orders: orders}
}

// Create publishes the only review of an item, by the buyer who received it
// (BR-ORD-7).
func (s *Service) Create(ctx context.Context, userID, itemID uuid.UUID, in Input) (Review, error) {
	var v validate.Fields
	if in.Rating < 1 || in.Rating > 5 {
		v.Add(apperr.Field{Name: "rating", Code: "OUT_OF_RANGE", Message: "Must be 1 to 5."})
	}

	v.OptionalMultilineText("comment", in.Comment, maxTextLen)
	if err := v.Err(); err != nil {
		return Review{}, err
	}

	productID, err := s.orders.ReceivedItem(ctx, userID, itemID)
	if err != nil {
		return Review{}, err
	}

	return s.repo.Insert(ctx, userID, itemID, productID, in)
}

// Reply sets the store's answer, or replaces it.
func (s *Service) Reply(ctx context.Context, storeID, id uuid.UUID, reply string) (Review, error) {
	var v validate.Fields
	v.MultilineText("reply", reply, maxTextLen)
	if err := v.Err(); err != nil {
		return Review{}, err
	}

	return s.repo.SetReply(ctx, storeID, id, reply)
}

// List returns one page of reviews of a visible product and whether there is more.
func (s *Service) List(
	ctx context.Context,
	productSlug string,
	beforeID *uuid.UUID,
	limit int,
) ([]Published, bool, error) {
	productID, err := s.products.VisibleProductID(ctx, productSlug)
	if err != nil {
		return nil, false, err
	}

	list, err := s.repo.List(ctx, productID, beforeID, limit+1)
	if err != nil {
		return nil, false, err
	}

	if len(list) > limit {
		return list[:limit], true, nil
	}

	return list, false, nil
}
