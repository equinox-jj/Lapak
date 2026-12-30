-- +goose Up
-- For the job that expires unpaid checkouts every minute.
CREATE INDEX checkouts_pending_idx ON checkouts (expires_at) WHERE status = 'pending';

-- +goose Down
DROP INDEX checkouts_pending_idx;
