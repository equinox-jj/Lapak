-- +goose Up
-- Why an admin gave the store its status. NULL when there is nothing to say.
ALTER TABLE stores ADD COLUMN status_reason text;

-- +goose Down
ALTER TABLE stores DROP COLUMN status_reason;
