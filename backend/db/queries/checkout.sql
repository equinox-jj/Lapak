-- name: InsertCheckout :one
-- Unpaid checkouts expire 15 minutes after stock is reserved (BR-PAY-2).
INSERT INTO checkouts (user_id, total, expires_at) VALUES (@user_id, @total, now() + interval '15 minutes')
RETURNING id;

-- name: CountPendingCheckouts :one
SELECT count(*) FROM checkouts WHERE user_id = @user_id AND status = 'pending';

-- name: ListUnpaidReservations :many
-- What the user's unpaid checkouts hold of each variant, and how many checkouts
-- reserved it without paying, now or in the last 24 hours.
SELECT r.variant_id, COALESCE(sum(r.quantity) FILTER (WHERE r.status = 'active'), 0)::bigint AS held,
       count(*) AS times
FROM checkouts c
JOIN stock_reservations r ON r.checkout_id = c.id
WHERE c.user_id = @user_id AND r.variant_id = ANY(@variant_ids::uuid[])
  AND (r.status = 'active' OR (r.status = 'released' AND c.expires_at > now() - interval '24 hours'))
GROUP BY r.variant_id;

-- name: InsertOrder :one
-- The date is the one in Jakarta.
INSERT INTO orders (checkout_id, store_id, order_number, shipping_address, shipping_service,
                    subtotal, shipping_fee, discount, total)
VALUES (@checkout_id, @store_id,
        'ORD-' || to_char(now() AT TIME ZONE 'Asia/Jakarta', 'YYYYMMDD') || '-' ||
            lpad(nextval('order_number_seq')::text, greatest(4, length(currval('order_number_seq')::text)), '0'),
        @shipping_address, @shipping_service, @subtotal, @shipping_fee, @discount, @total)
RETURNING id;

-- name: InsertOrderItems :exec
-- Each array has one entry per item.
INSERT INTO order_items (order_id, variant_id, product_name, unit_price, quantity)
SELECT unnest(@order_ids::uuid[]), unnest(@variant_ids::uuid[]), unnest(@product_names::text[]),
       unnest(@unit_prices::bigint[]), unnest(@quantities::bigint[]);

-- name: InsertStockReservations :exec
-- What the orders of the checkout hold, for as long as it can be paid.
INSERT INTO stock_reservations (checkout_id, variant_id, quantity, expires_at)
SELECT c.id, i.variant_id, i.quantity, c.expires_at
FROM checkouts c
JOIN orders o ON o.checkout_id = c.id
JOIN order_items i ON i.order_id = o.id
WHERE c.id = @checkout_id;

-- name: LogCheckoutOrders :exec
-- Records the current status of every order in the checkout (BR-ORD-1).
INSERT INTO order_status_history (order_id, status, changed_by, note)
SELECT id, status, sqlc.narg(changed_by), sqlc.narg(note) FROM orders WHERE checkout_id = @checkout_id;

-- name: GetCheckout :one
SELECT id, status, total, expires_at, voucher_code FROM checkouts WHERE id = @id AND user_id = @user_id;

-- name: ListCheckoutOrders :many
SELECT o.id, o.order_number, o.status, o.shipping_service, o.subtotal, o.shipping_fee, o.discount, o.total,
       s.id AS store_id, s.name AS store_name, s.slug AS store_slug
FROM orders o
JOIN stores s ON s.id = o.store_id
WHERE o.checkout_id = @checkout_id
ORDER BY s.name, s.id;

-- name: LockCheckout :one
SELECT status, total, expires_at, (expires_at <= now())::bool AS is_late FROM checkouts
WHERE id = @id AND user_id = @user_id
FOR UPDATE;

-- name: LockExpiredCheckout :one
-- The oldest unpaid checkout whose time is up. Leaves out those that another
-- worker or request is changing, and those that failed in this run.
SELECT id, user_id FROM checkouts
WHERE status = 'pending' AND expires_at <= now() AND id <> ALL(@failed::uuid[])
ORDER BY expires_at
LIMIT 1
FOR UPDATE SKIP LOCKED;

-- name: CloseCheckout :exec
UPDATE checkouts SET status = @status WHERE id = @id;

-- name: CloseCheckoutOrders :exec
UPDATE orders SET status = @status WHERE checkout_id = @checkout_id AND status = 'awaiting_payment';

-- name: CloseReservations :many
UPDATE stock_reservations SET status = @status WHERE checkout_id = @checkout_id AND status = 'active'
RETURNING variant_id, quantity;

-- name: SaveDraftCheckout :one
-- A user has one draft, which this renews (BR-PAY-3). The total is an estimate.
INSERT INTO checkouts (user_id, status, source, total, voucher_code, expires_at)
VALUES (@user_id, 'draft', 'agent', @total, sqlc.narg(voucher_code), now() + interval '24 hours')
ON CONFLICT (user_id) WHERE status = 'draft'
DO UPDATE SET total = excluded.total, voucher_code = excluded.voucher_code, expires_at = excluded.expires_at
RETURNING id, expires_at, (xmax = 0)::bool AS is_new;

-- name: ConfirmDraftCheckout :exec
-- From now on it is like one from InsertCheckout.
UPDATE checkouts SET status = 'pending', total = @total, voucher_code = NULL, expires_at = now() + interval '15 minutes'
WHERE id = @id;

-- name: ExpireDraftCheckouts :exec
UPDATE checkouts SET status = 'expired' WHERE status = 'draft' AND expires_at <= now();
