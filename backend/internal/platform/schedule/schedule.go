// Package schedule repeats jobs in the worker.
package schedule

import (
	"context"
	"log/slog"
	"time"

	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/platform/background"
)

// Job runs when the worker starts and then after every interval, which is also
// how long one run may take. Every worker runs it, so Run must allow others to do
// the same work at the same time. A run that fails is logged, and the next one
// tries again.
type Job struct {
	Name  string
	Every time.Duration
	Run   func(ctx context.Context) error
}

// AsJob registers a constructor that returns a Job.
func AsJob(constructor any) any {
	return fx.Annotate(constructor, fx.ResultTags(`group:"jobs"`))
}

var Module = fx.Module("schedule", fx.Invoke(fx.Annotate(start, fx.ParamTags(``, `group:"jobs"`))))

func start(lc fx.Lifecycle, jobs []Job) {
	for _, job := range jobs {
		background.Go(lc, job.loop)
	}
}

func (j Job) loop(ctx context.Context) {
	ticker := time.NewTicker(j.Every)
	defer ticker.Stop()

	for {
		j.runOnce(ctx)

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (j Job) runOnce(ctx context.Context) {
	runCtx, cancel := context.WithTimeout(ctx, j.Every)
	defer cancel()

	if err := j.Run(runCtx); err != nil && ctx.Err() == nil {
		slog.ErrorContext(ctx, "job failed, will run again", "job", j.Name, "error", err)
	}
}
