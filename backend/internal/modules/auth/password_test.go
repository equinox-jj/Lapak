package auth

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

func TestHashingWaitsForASlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := hashSlots
		hashSlots = make(chan struct{}, 1)
		defer func() { hashSlots = slots }()

		hashSlots <- struct{}{} // another login

		var e *apperr.Error
		if _, err := hashPassword(t.Context(), "x"); !errors.As(err, &e) || e.Code != "SERVICE_UNAVAILABLE" {
			t.Errorf("got %v", err)
		}

		gone, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := hashPassword(gone, "x"); !errors.Is(err, context.Canceled) {
			t.Errorf("got %v", err)
		}

		done := make(chan error, 1)
		go func() {
			_, err := hashPassword(t.Context(), "x")
			done <- err
		}()

		synctest.Wait()
		<-hashSlots // the other login is done
		if err := <-done; err != nil {
			t.Error(err)
		}

		if len(hashSlots) != 0 {
			t.Error("a slot was not given back")
		}
	})
}
