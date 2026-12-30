-- name: InsertVoucher :one
INSERT INTO vouchers (store_id, code, discount_type, discount_value, max_discount, min_spend,
                      usage_limit, per_user_limit, starts_at, ends_at)
VALUES (sqlc.narg(store_id), @code, @discount_type, @discount_value, sqlc.narg(max_discount), @min_spend,
        sqlc.narg(usage_limit), @per_user_limit, @starts_at, @ends_at)
RETURNING *;

-- name: ListVouchers :many
-- Those of a store, or of the platform when it is NULL. The cursor is the last
-- voucher of the previous page.
SELECT v.* FROM vouchers v
WHERE (v.store_id = sqlc.narg(store_id) OR (sqlc.narg(store_id)::uuid IS NULL AND v.store_id IS NULL))
  AND (sqlc.narg(before_id)::uuid IS NULL
       OR (v.starts_at, v.id) < (SELECT b.starts_at, b.id FROM vouchers b WHERE b.id = sqlc.narg(before_id)))
ORDER BY v.starts_at DESC, v.id DESC
LIMIT @max_rows::bigint;

-- name: LockVoucher :exec
-- Makes other checkouts with this voucher wait (BR-PRC-7).
SELECT id FROM vouchers WHERE code = @code FOR UPDATE;

-- name: GetVoucherForUse :one
SELECT sqlc.embed(v), (v.starts_at > now())::bool AS is_early, (v.ends_at <= now())::bool AS is_over,
       (SELECT count(*) FROM voucher_redemptions r WHERE r.voucher_id = v.id AND r.user_id = @user_id) AS used_by_user
FROM vouchers v WHERE v.code = @code;

-- name: RedeemVoucher :exec
WITH redeemed AS (
    INSERT INTO voucher_redemptions (voucher_id, checkout_id, user_id, amount)
    VALUES (@voucher_id, @checkout_id, @user_id, @amount)
)
UPDATE vouchers SET used_count = used_count + 1 WHERE id = @voucher_id;

-- name: ReturnVoucher :exec
-- Does nothing when the checkout has no voucher.
WITH returned AS (
    DELETE FROM voucher_redemptions WHERE checkout_id = @checkout_id RETURNING voucher_id
)
UPDATE vouchers v SET used_count = v.used_count - 1 FROM returned r WHERE v.id = r.voucher_id;

-- name: LockVoucherOf :one
-- Of this store, or of the platform when it is NULL.
SELECT * FROM vouchers
WHERE id = @id AND store_id IS NOT DISTINCT FROM sqlc.narg(store_id)
FOR UPDATE;

-- name: EndVoucher :one
-- Returns no row when it is already over. The start moves only when it is still to
-- come, because the end must be after it.
UPDATE vouchers
SET starts_at = LEAST(starts_at, now() - interval '1 microsecond'), ends_at = now()
WHERE id = @id AND ends_at > now()
RETURNING *;
