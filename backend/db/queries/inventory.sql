-- name: InsertStock :one
-- Every variant has one row, from when it is added.
INSERT INTO inventory (variant_id) VALUES (@variant_id) RETURNING low_stock_threshold;

-- name: SetLowStockThreshold :exec
UPDATE inventory SET low_stock_threshold = @low_stock_threshold::bigint WHERE variant_id = @variant_id;

-- name: ListStock :many
-- The variants of one product stay together. The cursor is the last variant of
-- the previous page.
SELECT v.id AS variant_id, v.sku, v.attributes, v.is_active, p.id AS product_id, p.name AS product_name,
       n.on_hand, n.reserved, n.low_stock_threshold
FROM products p
JOIN product_variants v ON v.product_id = p.id
JOIN inventory n ON n.variant_id = v.id
WHERE p.store_id = @store_id AND p.status <> 'archived'
  AND (NOT @only_low::bool OR n.on_hand - n.reserved <= n.low_stock_threshold)
  AND (sqlc.narg(after_id)::uuid IS NULL
       OR (p.name, p.id, v.sku) > (SELECT ap.name, ap.id, av.sku
                                   FROM product_variants av JOIN products ap ON ap.id = av.product_id
                                   WHERE av.id = sqlc.narg(after_id)))
ORDER BY p.name, p.id, v.sku
LIMIT @max_rows::bigint;

-- name: GetStock :one
SELECT v.id AS variant_id, v.sku, v.attributes, v.is_active, p.id AS product_id, p.name AS product_name,
       n.on_hand, n.reserved, n.low_stock_threshold
FROM products p
JOIN product_variants v ON v.product_id = p.id
JOIN inventory n ON n.variant_id = v.id
WHERE v.id = @variant_id AND p.store_id = @store_id;

-- Each change below is one conditional update, which returns no row when it is
-- not possible (BR-INV-2).

-- name: ChangeOnHand :one
UPDATE inventory SET on_hand = on_hand + @delta::bigint
WHERE variant_id = @variant_id AND on_hand + @delta::bigint BETWEEN reserved AND @max_on_hand::bigint
RETURNING *;

-- name: ReserveStock :one
UPDATE inventory SET reserved = reserved + @quantity::bigint
WHERE variant_id = @variant_id AND on_hand - reserved >= @quantity::bigint
RETURNING *;

-- name: ReleaseStock :execrows
UPDATE inventory SET reserved = reserved - @quantity::bigint
WHERE variant_id = @variant_id AND reserved >= @quantity::bigint;

-- name: ConsumeStock :execrows
UPDATE inventory SET on_hand = on_hand - @quantity::bigint, reserved = reserved - @quantity::bigint
WHERE variant_id = @variant_id AND reserved >= @quantity::bigint;

-- name: ReturnStock :exec
-- Has no maximum, because the units were in stock before.
UPDATE inventory SET on_hand = on_hand + @quantity::bigint WHERE variant_id = @variant_id;

-- name: InsertStockMovement :exec
INSERT INTO stock_movements (variant_id, quantity, reason, ref_id)
VALUES (@variant_id, @quantity::bigint, @reason, sqlc.narg(ref_id));
