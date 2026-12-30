-- name: ListBuyerOrders :many
-- The cursor is the last order of the previous page.
SELECT o.id, o.order_number, o.status, o.total, o.created_at,
       s.id AS store_id, s.name AS store_name, s.slug AS store_slug,
       (o.shipping_address->>'recipientName')::text AS recipient_name,
       (SELECT sum(i.quantity) FROM order_items i WHERE i.order_id = o.id)::bigint AS units,
       (SELECT i.product_name FROM order_items i WHERE i.order_id = o.id
        ORDER BY i.product_name, i.id LIMIT 1)::text AS product_name,
       COALESCE((SELECT m.object_key FROM order_items i
                 JOIN product_variants v ON v.id = i.variant_id
                 JOIN product_images m ON m.product_id = v.product_id
                 WHERE i.order_id = o.id
                 ORDER BY i.product_name, i.id, m.position, m.id LIMIT 1), '')::text AS image_key
FROM orders o
JOIN checkouts c ON c.id = o.checkout_id
JOIN stores s ON s.id = o.store_id
WHERE c.user_id = @user_id
  AND (sqlc.narg(status)::text IS NULL OR o.status = sqlc.narg(status))
  AND (sqlc.narg(before_id)::uuid IS NULL
       OR (o.created_at, o.id) < (SELECT b.created_at, b.id FROM orders b WHERE b.id = sqlc.narg(before_id)))
ORDER BY o.created_at DESC, o.id DESC
LIMIT @max_rows::bigint;

-- name: ListStoreOrders :many
-- Stores do not see orders that were never paid. The cursor is the last order of the previous page.
SELECT o.id, o.order_number, o.status, o.total, o.created_at,
       s.id AS store_id, s.name AS store_name, s.slug AS store_slug,
       (o.shipping_address->>'recipientName')::text AS recipient_name,
       (SELECT sum(i.quantity) FROM order_items i WHERE i.order_id = o.id)::bigint AS units,
       (SELECT i.product_name FROM order_items i WHERE i.order_id = o.id
        ORDER BY i.product_name, i.id LIMIT 1)::text AS product_name,
       COALESCE((SELECT m.object_key FROM order_items i
                 JOIN product_variants v ON v.id = i.variant_id
                 JOIN product_images m ON m.product_id = v.product_id
                 WHERE i.order_id = o.id
                 ORDER BY i.product_name, i.id, m.position, m.id LIMIT 1), '')::text AS image_key
FROM orders o
JOIN checkouts c ON c.id = o.checkout_id
JOIN stores s ON s.id = o.store_id
WHERE o.store_id = @store_id AND c.status = 'paid'
  AND (sqlc.narg(status)::text IS NULL OR o.status = sqlc.narg(status))
  AND (sqlc.narg(before_id)::uuid IS NULL
       OR (o.created_at, o.id) < (SELECT b.created_at, b.id FROM orders b WHERE b.id = sqlc.narg(before_id)))
ORDER BY o.created_at DESC, o.id DESC
LIMIT @max_rows::bigint;

-- Queries that take a user and a store expect exactly one of them, and NULL for
-- the other.

-- name: LockOrder :one
SELECT o.id, o.checkout_id, o.status, o.total, o.shipping_service
FROM orders o JOIN checkouts c ON c.id = o.checkout_id
WHERE o.id = @id
  AND (c.user_id = sqlc.narg(user_id) OR (o.store_id = sqlc.narg(store_id) AND c.status = 'paid'))
FOR UPDATE OF o;

-- name: GetOrder :one
SELECT o.*, c.user_id, s.name AS store_name, s.slug AS store_slug
FROM orders o
JOIN checkouts c ON c.id = o.checkout_id
JOIN stores s ON s.id = o.store_id
WHERE o.id = @id
  AND (c.user_id = sqlc.narg(user_id) OR (o.store_id = sqlc.narg(store_id) AND c.status = 'paid'));

-- name: ListOrderItems :many
-- The name and price are those at purchase time.
SELECT i.id, i.variant_id, i.product_name, i.unit_price, i.quantity, v.attributes, p.slug AS product_slug,
       COALESCE((SELECT m.object_key FROM product_images m WHERE m.product_id = p.id
                 ORDER BY m.position, m.id LIMIT 1), '')::text AS image_key,
       r.id AS review_id, r.rating, r.comment, r.seller_reply, r.created_at AS reviewed_at
FROM order_items i
JOIN product_variants v ON v.id = i.variant_id
JOIN products p ON p.id = v.product_id
LEFT JOIN reviews r ON r.order_item_id = i.id
WHERE i.order_id = @order_id
ORDER BY i.product_name, i.id;

-- name: GetBoughtItem :one
-- An order item of this buyer.
SELECT v.product_id, o.status
FROM order_items i
JOIN product_variants v ON v.id = i.variant_id
JOIN orders o ON o.id = i.order_id
JOIN checkouts c ON c.id = o.checkout_id
WHERE i.id = @id AND c.user_id = @user_id;

-- name: ListOrderHistory :many
-- After an entry, or everything after 0.
SELECT id, status, changed_by, note, created_at FROM order_status_history
WHERE order_id = @order_id AND id > @after_id
ORDER BY id;

-- name: ListOrderRefunds :many
SELECT amount, status, created_at FROM refunds WHERE order_id = @order_id ORDER BY created_at, id;

-- name: GetShipment :one
SELECT * FROM shipments WHERE order_id = @order_id;

-- name: SetOrderStatus :exec
UPDATE orders SET status = @status WHERE id = @id;

-- name: LogOrder :exec
INSERT INTO order_status_history (order_id, status, changed_by, note)
VALUES (@order_id, @status, sqlc.narg(changed_by), sqlc.narg(note));

-- name: InsertShipment :exec
INSERT INTO shipments (order_id, courier, service, tracking_number, shipped_at)
VALUES (@order_id, @courier, @service::text, @tracking_number::text, now());

-- name: SetShipmentDelivered :exec
UPDATE shipments SET delivered_at = now() WHERE order_id = @order_id;

-- name: LockOrdersToDeliver :many
-- Shipped 7 days ago and not confirmed (BR-ORD-3). Leaves out those that another
-- worker or request is changing.
SELECT o.id FROM orders o JOIN shipments s ON s.order_id = o.id
WHERE o.status = 'shipped' AND s.shipped_at <= now() - interval '7 days'
ORDER BY s.shipped_at
LIMIT @max_rows::bigint
FOR UPDATE OF o SKIP LOCKED;

-- name: LockOrdersToComplete :many
-- Delivered 3 days ago with no open return (BR-ORD-4).
SELECT o.id FROM orders o JOIN shipments s ON s.order_id = o.id
WHERE o.status = 'delivered' AND s.delivered_at <= now() - interval '3 days'
  AND NOT EXISTS (SELECT FROM return_requests r
                  WHERE r.order_id = o.id AND r.status IN ('requested','approved','received'))
ORDER BY s.delivered_at
LIMIT @max_rows::bigint
FOR UPDATE OF o SKIP LOCKED;

-- name: SumStoreDays :many
-- The days that have orders, in Jakarta time. An order that is neither awaiting
-- payment nor cancelled was paid.
SELECT (created_at AT TIME ZONE 'Asia/Jakarta')::date AS day, count(*) AS orders, sum(total)::bigint AS revenue
FROM orders
WHERE store_id = @store_id AND status NOT IN ('awaiting_payment','cancelled')
  AND created_at >= @start_at AND created_at < @end_at
GROUP BY day
ORDER BY day;

-- name: ListTopProducts :many
-- Of the orders that SumStoreDays counts.
SELECT p.id, p.name, p.slug, t.units, t.sales,
       COALESCE((SELECT m.object_key FROM product_images m WHERE m.product_id = p.id
                 ORDER BY m.position, m.id LIMIT 1), '')::text AS image_key
FROM (
    SELECT v.product_id, sum(i.quantity)::bigint AS units, sum(i.unit_price * i.quantity)::bigint AS sales
    FROM orders o
    JOIN order_items i ON i.order_id = o.id
    JOIN product_variants v ON v.id = i.variant_id
    WHERE o.store_id = @store_id AND o.status NOT IN ('awaiting_payment','cancelled')
      AND o.created_at >= @start_at AND o.created_at < @end_at
    GROUP BY v.product_id
) t
JOIN products p ON p.id = t.product_id
ORDER BY t.sales DESC, t.units DESC, p.id
LIMIT @max_rows::bigint;
