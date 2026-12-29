-- +goose Up
-- Why an admin blocked the product. NULL unless it is blocked.
ALTER TABLE products ADD COLUMN block_reason text;

-- +goose Down
ALTER TABLE products DROP COLUMN block_reason;
