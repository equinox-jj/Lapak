-- +goose Up
-- One voucher per checkout (BR-PRC-4). Also finds the redemption of a checkout that ends unpaid.
ALTER TABLE voucher_redemptions ADD CONSTRAINT voucher_redemptions_checkout_id_key UNIQUE (checkout_id);

-- For counting the uses of one person.
CREATE INDEX voucher_redemptions_user_idx ON voucher_redemptions (voucher_id, user_id);

CREATE INDEX vouchers_store_idx ON vouchers (store_id, starts_at DESC, id DESC);

-- +goose Down
DROP INDEX vouchers_store_idx;
DROP INDEX voucher_redemptions_user_idx;
ALTER TABLE voucher_redemptions DROP CONSTRAINT voucher_redemptions_checkout_id_key;
