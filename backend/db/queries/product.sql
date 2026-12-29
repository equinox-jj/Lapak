-- name: InsertProduct :one
-- Returns no row when the slug is taken.
INSERT INTO products (store_id, category_id, name, slug, description)
VALUES (@store_id, @category_id, @name, @slug, @description)
ON CONFLICT (slug) DO NOTHING
RETURNING id, category_id, name, slug, description, status, block_reason, created_at, updated_at;

-- name: LockProduct :one
-- Changes to a product and its variants take turns.
SELECT id, category_id, name, slug, description, status, block_reason, created_at, updated_at
FROM products
WHERE id = @id AND store_id = @store_id
FOR UPDATE;

-- name: ListStoreProducts :many
-- Newest first. The cursor is the last product of the previous page.
SELECT p.id, p.category_id, p.name, p.slug, p.description, p.status, p.block_reason, p.created_at, p.updated_at
FROM products p
WHERE p.store_id = @store_id
  AND (sqlc.narg(status)::text IS NULL OR p.status = sqlc.narg(status))
  AND (sqlc.narg(before_id)::uuid IS NULL
       OR (p.created_at, p.id) < (SELECT b.created_at, b.id FROM products b WHERE b.id = sqlc.narg(before_id)))
ORDER BY p.created_at DESC, p.id DESC
LIMIT @max_rows::bigint;

-- name: ListAdminProducts :many
-- Every store, newest first. The cursor is the last product of the previous page.
SELECT p.id, p.category_id, p.name, p.slug, p.description, p.status, p.block_reason, p.created_at, p.updated_at,
       s.id AS store_id, s.name AS store_name, s.slug AS store_slug
FROM products p
JOIN stores s ON s.id = p.store_id
WHERE (sqlc.narg(query)::text IS NULL OR p.search_tsv @@ websearch_to_tsquery('simple', sqlc.narg(query)))
  AND (sqlc.narg(status)::text IS NULL OR p.status = sqlc.narg(status))
  AND (sqlc.narg(before_id)::uuid IS NULL
       OR (p.created_at, p.id) < (SELECT b.created_at, b.id FROM products b WHERE b.id = sqlc.narg(before_id)))
ORDER BY p.created_at DESC, p.id DESC
LIMIT @max_rows::bigint;

-- name: UpdateProduct :one
UPDATE products
SET category_id = @category_id, name = @name, description = @description, status = @status, updated_at = now()
WHERE id = @id
RETURNING updated_at;

-- name: ListVariants :many
SELECT * FROM product_variants WHERE product_id = ANY(@product_ids::uuid[]) ORDER BY sku;

-- name: ListImages :many
SELECT * FROM product_images WHERE product_id = ANY(@product_ids::uuid[]) ORDER BY position, id;

-- name: DeleteImages :exec
DELETE FROM product_images WHERE product_id = @product_id;

-- name: InsertImages :exec
-- In the order of the keys.
INSERT INTO product_images (product_id, object_key, position)
SELECT @product_id, k.object_key, k.n - 1
FROM unnest(@object_keys::text[]) WITH ORDINALITY AS k (object_key, n);

-- name: InsertVariant :one
INSERT INTO product_variants (product_id, sku, attributes, price, weight_grams)
VALUES (@product_id, @sku, @attributes, @price, @weight_grams)
RETURNING *;

-- name: GetVariantProduct :one
SELECT p.id FROM products p JOIN product_variants v ON v.product_id = p.id
WHERE v.id = @variant_id AND p.store_id = @store_id;

-- name: UpdateVariant :exec
UPDATE product_variants SET price = @price, is_active = @is_active WHERE id = @id;

-- name: UpdateMinPrice :exec
UPDATE products p
SET min_price = (SELECT min(v.price) FROM product_variants v WHERE v.product_id = p.id AND v.is_active)
WHERE p.id = @id;

-- name: LockProductStatus :one
-- For admins, in any store.
SELECT status FROM products WHERE id = @id FOR UPDATE;

-- name: SetProductBlock :exec
-- A NULL reason removes the previous one.
UPDATE products SET status = @status, block_reason = sqlc.narg(block_reason), updated_at = now() WHERE id = @id;

-- name: HasProducts :one
SELECT EXISTS (SELECT FROM products WHERE store_id = @store_id);

-- name: InsertStock :exec
-- The first stock of a new variant, with its movement.
WITH stock AS (
    INSERT INTO inventory (variant_id, on_hand) VALUES (@variant_id, @quantity)
)
INSERT INTO stock_movements (variant_id, quantity, reason)
SELECT @variant_id, @quantity, 'restock' WHERE @quantity::int > 0;
