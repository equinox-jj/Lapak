package notification

import (
	"context"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

type Service struct{ repo *Repository }

func NewService(repo *Repository) *Service { return &Service{repo: repo} }

// List returns one page of notifications and whether there is more.
func (s *Service) List(ctx context.Context, userID uuid.UUID, f Filter, limit int) ([]Notification, bool, error) {
	list, err := s.repo.List(ctx, userID, f, limit+1)
	if err != nil {
		return nil, false, err
	}

	if len(list) > limit {
		return list[:limit], true, nil
	}

	return list, false, nil
}

func (s *Service) Read(ctx context.Context, userID, id uuid.UUID) error {
	return s.repo.Read(ctx, userID, id)
}

// Preferences returns every type on every channel. What the user never changed
// is on.
func (s *Service) Preferences(ctx context.Context, userID uuid.UUID) ([]Preference, error) {
	changed, err := s.repo.Preferences(ctx, userID)
	if err != nil {
		return nil, err
	}

	var list []Preference
	for _, t := range types {
		for _, c := range channels {
			p := Preference{Type: t, Channel: c, Enabled: true}
			for _, own := range changed {
				if own.Type == t && own.Channel == c {
					p.Enabled = own.Enabled
				}
			}

			list = append(list, p)
		}
	}

	return list, nil
}

func (s *Service) SetPreference(ctx context.Context, userID uuid.UUID, p Preference) error {
	return s.repo.SetPreference(ctx, userID, p)
}

// SetPhone makes a phone get push until its session ends.
func (s *Service) SetPhone(ctx context.Context, p Phone) error {
	var v validate.Fields
	v.Text("token", p.Token, maxPushTokenLen)
	if err := v.Err(); err != nil {
		return err
	}

	return s.repo.SetPhone(ctx, p)
}
