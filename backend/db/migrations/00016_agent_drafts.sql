-- +goose Up
-- What an assistant chose for a draft. The user decides when confirming.
ALTER TABLE checkouts ADD COLUMN voucher_code text;

-- One draft per user. Also finds the drafts that are too old.
CREATE UNIQUE INDEX checkouts_draft_user_idx ON checkouts (user_id) WHERE status = 'draft';

CREATE INDEX agent_tokens_user_idx ON agent_tokens (user_id);

-- +goose Down
DROP INDEX agent_tokens_user_idx;
DROP INDEX checkouts_draft_user_idx;
ALTER TABLE checkouts DROP COLUMN voucher_code;
