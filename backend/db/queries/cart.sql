-- A cart belongs to a user or to a guest. Queries that take both expect exactly
-- one of them, and NULL for the other.

-- name: LockUserCart :one
-- Adds the cart when there is none. Changes to one cart take turns.
INSERT INTO carts (user_id) VALUES (@user_id::uuid)
ON CONFLICT (user_id) DO UPDATE SET updated_at = now()
RETURNING id;

-- name: LockGuestCart :one
INSERT INTO carts (guest_token) VALUES (@guest_token::text)
ON CONFLICT (guest_token) DO UPDATE SET updated_at = now()
RETURNING id;

-- name: ListCartItems :many
-- By store. Items that are no longer sold stay in the list.
SELECT i.variant_id, i.quantity, v.sku, v.attributes, v.price, v.weight_grams,
       p.id AS product_id, p.name AS product_name, p.slug AS product_slug,
       s.id AS store_id, s.name AS store_name, s.slug AS store_slug,
       COALESCE(s.owner_id = c.user_id, false)::bool AS is_own,
       COALESCE((SELECT m.object_key FROM product_images m WHERE m.product_id = p.id
                 ORDER BY m.position, m.id LIMIT 1), '')::text AS image_key,
       (v.is_active AND p.status = 'active' AND s.status = 'approved')::bool AS is_sold,
       (n.on_hand - n.reserved)::int AS available
FROM carts c
JOIN cart_items i ON i.cart_id = c.id
JOIN product_variants v ON v.id = i.variant_id
JOIN inventory n ON n.variant_id = v.id
JOIN products p ON p.id = v.product_id
JOIN stores s ON s.id = p.store_id
WHERE c.user_id = sqlc.narg(user_id) OR c.guest_token = sqlc.narg(guest_token)
ORDER BY s.name, s.id, p.name, p.id, v.sku;

-- name: GetCartVariant :one
SELECT (v.is_active AND p.status = 'active' AND s.status = 'approved')::bool AS is_sold,
       COALESCE(s.owner_id = sqlc.narg(user_id), false)::bool AS is_own,
       (n.on_hand - n.reserved)::int AS available
FROM product_variants v
JOIN inventory n ON n.variant_id = v.id
JOIN products p ON p.id = v.product_id
JOIN stores s ON s.id = p.store_id
WHERE v.id = @variant_id;

-- name: CountOtherCartItems :one
SELECT count(*) FROM cart_items WHERE cart_id = @cart_id AND variant_id <> @variant_id;

-- name: SetCartItem :exec
INSERT INTO cart_items (cart_id, variant_id, quantity) VALUES (@cart_id, @variant_id, @quantity::bigint)
ON CONFLICT (cart_id, variant_id) DO UPDATE SET quantity = EXCLUDED.quantity;

-- name: DeleteCartItem :exec
DELETE FROM cart_items i USING carts c
WHERE c.id = i.cart_id AND i.variant_id = @variant_id
  AND (c.user_id = sqlc.narg(user_id) OR c.guest_token = sqlc.narg(guest_token));

-- name: DeleteBoughtCartItems :exec
-- Each array has one entry per variant.
DELETE FROM cart_items i
USING (SELECT unnest(@variant_ids::uuid[]) AS variant_id, unnest(@quantities::bigint[]) AS quantity) b
WHERE i.cart_id = @cart_id AND i.variant_id = b.variant_id AND i.quantity <= b.quantity;

-- name: SubtractBoughtCartItems :exec
UPDATE cart_items i SET quantity = i.quantity - b.quantity
FROM (SELECT unnest(@variant_ids::uuid[]) AS variant_id, unnest(@quantities::bigint[]) AS quantity) b
WHERE i.cart_id = @cart_id AND i.variant_id = b.variant_id AND i.quantity > b.quantity;

-- name: LockExistingGuestCart :one
SELECT id FROM carts WHERE guest_token = @guest_token::text FOR UPDATE;

-- name: MergeSharedCartItems :exec
-- Adds the guest's quantities to items that the user's cart also has. Sold-out
-- items stay as they are.
UPDATE cart_items u
SET quantity = least(u.quantity + g.quantity, n.on_hand - n.reserved, @max_quantity::bigint)
FROM cart_items g JOIN inventory n ON n.variant_id = g.variant_id
WHERE u.cart_id = @cart_id AND g.cart_id = @guest_cart_id AND g.variant_id = u.variant_id
  AND n.on_hand > n.reserved;

-- name: MergeNewCartItems :exec
-- Copies the guest's other items that the user can buy, while there is room.
INSERT INTO cart_items (cart_id, variant_id, quantity)
SELECT @cart_id, g.variant_id, least(g.quantity, n.on_hand - n.reserved, @max_quantity::bigint)
FROM cart_items g
JOIN inventory n ON n.variant_id = g.variant_id
JOIN product_variants v ON v.id = g.variant_id
JOIN products p ON p.id = v.product_id
JOIN stores s ON s.id = p.store_id
WHERE g.cart_id = @guest_cart_id
  AND v.is_active AND p.status = 'active' AND s.status = 'approved' AND s.owner_id <> @user_id
  AND n.on_hand > n.reserved
  AND NOT EXISTS (SELECT FROM cart_items u WHERE u.cart_id = @cart_id AND u.variant_id = g.variant_id)
ORDER BY g.variant_id
LIMIT @room::bigint;

-- name: DeleteCart :exec
DELETE FROM carts WHERE id = @id;
