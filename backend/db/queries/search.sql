-- Queries of the public catalog. A product is visible while it is active and its
-- store is approved (BR-CAT-3). The three searches differ only in their order,
-- because each order needs its own index. in_stock is not an EXISTS, which
-- PostgreSQL may answer by reading the stock of every product.

-- name: SearchNewest :many
-- One page, newest first. The cursor is the last product of the previous page.
SELECT p.id, p.name, p.slug, p.min_price::bigint AS min_price, s.id AS store_id, s.name AS store_name, s.slug AS store_slug,
       COALESCE((SELECT i.object_key FROM product_images i WHERE i.product_id = p.id
                 ORDER BY i.position, i.id LIMIT 1), '')::text AS image_key,
       COALESCE((SELECT bool_or(n.on_hand > n.reserved)
                 FROM product_variants v JOIN inventory n ON n.variant_id = v.id
                 WHERE v.product_id = p.id AND v.is_active), false)::boolean AS in_stock
FROM products p
JOIN stores s ON s.id = p.store_id AND s.status = 'approved'
WHERE p.status = 'active' AND p.min_price IS NOT NULL
  AND (sqlc.narg(query)::text IS NULL OR p.search_tsv @@ websearch_to_tsquery('simple', sqlc.narg(query)))
  AND (sqlc.narg(category_ids)::uuid[] IS NULL OR p.category_id = ANY(sqlc.narg(category_ids)))
  AND (sqlc.narg(store_slug)::text IS NULL OR s.slug = sqlc.narg(store_slug))
  AND (sqlc.narg(min_price)::bigint IS NULL OR p.min_price >= sqlc.narg(min_price))
  AND (sqlc.narg(max_price)::bigint IS NULL OR p.min_price <= sqlc.narg(max_price))
  AND (sqlc.narg(after_id)::uuid IS NULL
       OR (p.created_at, p.id) < (SELECT a.created_at, a.id FROM products a WHERE a.id = sqlc.narg(after_id)))
ORDER BY p.created_at DESC, p.id DESC
LIMIT @max_rows::bigint;

-- name: SearchCheapest :many
-- One page, lowest price first. The cursor is the last product of the previous page.
SELECT p.id, p.name, p.slug, p.min_price::bigint AS min_price, s.id AS store_id, s.name AS store_name, s.slug AS store_slug,
       COALESCE((SELECT i.object_key FROM product_images i WHERE i.product_id = p.id
                 ORDER BY i.position, i.id LIMIT 1), '')::text AS image_key,
       COALESCE((SELECT bool_or(n.on_hand > n.reserved)
                 FROM product_variants v JOIN inventory n ON n.variant_id = v.id
                 WHERE v.product_id = p.id AND v.is_active), false)::boolean AS in_stock
FROM products p
JOIN stores s ON s.id = p.store_id AND s.status = 'approved'
WHERE p.status = 'active' AND p.min_price IS NOT NULL
  AND (sqlc.narg(query)::text IS NULL OR p.search_tsv @@ websearch_to_tsquery('simple', sqlc.narg(query)))
  AND (sqlc.narg(category_ids)::uuid[] IS NULL OR p.category_id = ANY(sqlc.narg(category_ids)))
  AND (sqlc.narg(store_slug)::text IS NULL OR s.slug = sqlc.narg(store_slug))
  AND (sqlc.narg(min_price)::bigint IS NULL OR p.min_price >= sqlc.narg(min_price))
  AND (sqlc.narg(max_price)::bigint IS NULL OR p.min_price <= sqlc.narg(max_price))
  AND (sqlc.narg(after_id)::uuid IS NULL
       OR (p.min_price, p.id) > (SELECT a.min_price, a.id FROM products a WHERE a.id = sqlc.narg(after_id)))
ORDER BY p.min_price, p.id
LIMIT @max_rows::bigint;

-- name: SearchPriciest :many
-- One page, highest price first. The cursor is the last product of the previous page.
SELECT p.id, p.name, p.slug, p.min_price::bigint AS min_price, s.id AS store_id, s.name AS store_name, s.slug AS store_slug,
       COALESCE((SELECT i.object_key FROM product_images i WHERE i.product_id = p.id
                 ORDER BY i.position, i.id LIMIT 1), '')::text AS image_key,
       COALESCE((SELECT bool_or(n.on_hand > n.reserved)
                 FROM product_variants v JOIN inventory n ON n.variant_id = v.id
                 WHERE v.product_id = p.id AND v.is_active), false)::boolean AS in_stock
FROM products p
JOIN stores s ON s.id = p.store_id AND s.status = 'approved'
WHERE p.status = 'active' AND p.min_price IS NOT NULL
  AND (sqlc.narg(query)::text IS NULL OR p.search_tsv @@ websearch_to_tsquery('simple', sqlc.narg(query)))
  AND (sqlc.narg(category_ids)::uuid[] IS NULL OR p.category_id = ANY(sqlc.narg(category_ids)))
  AND (sqlc.narg(store_slug)::text IS NULL OR s.slug = sqlc.narg(store_slug))
  AND (sqlc.narg(min_price)::bigint IS NULL OR p.min_price >= sqlc.narg(min_price))
  AND (sqlc.narg(max_price)::bigint IS NULL OR p.min_price <= sqlc.narg(max_price))
  AND (sqlc.narg(after_id)::uuid IS NULL
       OR (p.min_price, p.id) < (SELECT a.min_price, a.id FROM products a WHERE a.id = sqlc.narg(after_id)))
ORDER BY p.min_price DESC, p.id DESC
LIMIT @max_rows::bigint;

-- name: ListCategoryBranch :many
-- A category and everything below it. No rows when there is no such category.
WITH RECURSIVE branch AS (
    SELECT c.id FROM categories c WHERE c.slug = @slug
    UNION
    SELECT c.id FROM categories c JOIN branch b ON c.parent_id = b.id
)
SELECT id FROM branch;

-- name: GetVisibleProduct :one
SELECT p.id, p.category_id, p.name, p.slug, p.description,
       s.id AS store_id, s.name AS store_name, s.slug AS store_slug
FROM products p
JOIN stores s ON s.id = p.store_id AND s.status = 'approved'
WHERE p.slug = @slug AND p.status = 'active';

-- name: ListAvailableVariants :many
SELECT sqlc.embed(v), COALESCE(n.on_hand - n.reserved, 0)::int AS available
FROM product_variants v
LEFT JOIN inventory n ON n.variant_id = v.id
WHERE v.product_id = @product_id AND v.is_active
ORDER BY v.sku;

-- name: GetProductRating :one
-- The average is 0 without reviews.
SELECT count(*) AS reviews, COALESCE(round(avg(rating), 1), 0)::float8 AS average
FROM reviews WHERE product_id = @product_id;

-- name: SuggestNames :many
-- The inner limit keeps short queries fast, which can match a large part of the
-- catalog.
SELECT DISTINCT m.name FROM (
    SELECT p.name FROM products p
    JOIN stores s ON s.id = p.store_id AND s.status = 'approved'
    WHERE p.status = 'active' AND to_tsvector('simple', p.name) @@ to_tsquery('simple', @prefix_query)
    LIMIT 200
) m
ORDER BY m.name
LIMIT @max_rows::bigint;
