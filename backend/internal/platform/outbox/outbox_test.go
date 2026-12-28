//go:build integration

package outbox

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// setup returns a relay for a topic no other test uses, holding one event.
func setup(t *testing.T, handle func(context.Context, []byte) error) (r *relay, pool *pgxpool.Pool, topic string) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(pool.Close)

	topic = "test." + uuid.NewString()
	if r, err = newRelay(pool, []Handler{{Topic: topic, Handle: handle}}); err != nil {
		t.Fatal(err)
	}

	exec(t, pool, `INSERT INTO outbox_events (topic, payload) VALUES ($1, '{"n":1}')`, topic)
	return r, pool, topic
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func deliver(t *testing.T, r *relay, want bool) {
	t.Helper()
	if found, err := r.deliverNext(t.Context()); err != nil || found != want {
		t.Fatalf("got %v %v, want %v", found, err, want)
	}
}

func TestDeliversOnce(t *testing.T) {
	var got []string
	r, _, _ := setup(t, func(_ context.Context, payload []byte) error {
		got = append(got, string(payload))
		return nil
	})

	deliver(t, r, true)
	deliver(t, r, false)
	if len(got) != 1 || got[0] != `{"n": 1}` {
		t.Errorf("handled %q", got)
	}
}

func TestRetriesWithBackoffThenStops(t *testing.T) {
	calls := 0
	r, pool, topic := setup(t, func(context.Context, []byte) error {
		calls++
		return errors.New("mail server is down")
	})

	for attempt, wantDelay := range []int{30, 60, 120, 240, 480, 960, 1920, 3600, 3600, 3600} {
		deliver(t, r, true)
		deliver(t, r, false) // not due yet

		var delay int
		err := pool.QueryRow(t.Context(),
			`SELECT round(extract(epoch FROM next_attempt_at - now()) / 10) * 10 FROM outbox_events WHERE topic = $1`,
			topic).Scan(&delay)
		if err != nil || delay != wantDelay {
			t.Fatalf("after attempt %d: delay %d, want %d (%v)", attempt+1, delay, wantDelay, err)
		}

		exec(t, pool, `UPDATE outbox_events SET next_attempt_at = now() WHERE topic = $1`, topic)
	}

	deliver(t, r, false)
	if calls != 10 {
		t.Errorf("tried %d times", calls)
	}
}

func TestLeavesTopicsWithoutAHandler(t *testing.T) {
	r, pool, _ := setup(t, func(context.Context, []byte) error { return nil })
	deliver(t, r, true)

	other := "test." + uuid.NewString()
	exec(t, pool, `INSERT INTO outbox_events (topic, payload) VALUES ($1, '{}')`, other)
	deliver(t, r, false)

	var attempts int
	err := pool.QueryRow(t.Context(), `SELECT attempts FROM outbox_events WHERE topic = $1`, other).Scan(&attempts)
	if err != nil || attempts != 0 {
		t.Errorf("attempts %d, %v", attempts, err)
	}
}
