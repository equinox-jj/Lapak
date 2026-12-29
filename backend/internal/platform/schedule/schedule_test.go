package schedule

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"go.uber.org/fx/fxtest"
)

func TestJobsRepeatUntilTheAppStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failing, slow := 0, 0
		lc := fxtest.NewLifecycle(t)
		start(lc, []Job{
			{Name: "failing", Every: time.Minute, Run: func(context.Context) error {
				failing++
				return errors.New("no database")
			}},
			{Name: "slow", Every: time.Minute, Run: func(ctx context.Context) error {
				slow++
				<-ctx.Done() // ends by the time limit
				return ctx.Err()
			}},
		})

		lc.RequireStart()
		time.Sleep(150 * time.Second)
		lc.RequireStop()

		if failing != 3 || slow != 3 {
			t.Errorf("ran %d and %d times, want 3", failing, slow)
		}

		time.Sleep(time.Hour)
		if failing != 3 || slow != 3 {
			t.Error("still runs after the app stopped")
		}
	})
}
