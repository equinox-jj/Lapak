-- +goose Up
-- An event with no published_at after 10 attempts is dead: it stays here for
-- inspection and is not tried again.
ALTER TABLE outbox_events
  ADD COLUMN attempts        int NOT NULL DEFAULT 0,
  ADD COLUMN next_attempt_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX outbox_events_pending_idx ON outbox_events (next_attempt_at) WHERE published_at IS NULL;

-- +goose Down
DROP INDEX outbox_events_pending_idx;
ALTER TABLE outbox_events DROP COLUMN next_attempt_at, DROP COLUMN attempts;
