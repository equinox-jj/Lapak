-- name: InsertPayment :one
-- Returns no row when the ID is taken.
INSERT INTO payments (id, checkout_id, provider, method, amount)
VALUES (@id, @checkout_id, @provider, @method::text, @amount)
ON CONFLICT (id) DO NOTHING
RETURNING id;

-- name: GetPayment :one
SELECT p.id, p.checkout_id, COALESCE(p.method, '')::text AS method, p.amount, p.status,
       COALESCE(p.payment_url, '')::text AS payment_url, c.user_id
FROM payments p JOIN checkouts c ON c.id = p.checkout_id
WHERE p.id = @id AND p.provider = @provider;

-- name: SetPaymentPage :exec
UPDATE payments SET provider_ref = @provider_ref::text, payment_url = @payment_url::text WHERE id = @id;

-- name: FailPayment :exec
UPDATE payments SET status = 'failed' WHERE id = @id AND status = 'pending';

-- name: ReceivePayment :exec
-- The status is succeeded, or refunded when the money goes back.
UPDATE payments SET status = @status, provider_ref = @provider_ref::text, paid_at = now() WHERE id = @id;

-- name: InsertWebhookEvent :one
-- Returns no row for an event that arrived before. Waits for another transaction
-- that is handling the same event.
INSERT INTO payment_webhook_events (provider, event_id, payload) VALUES (@provider, @event_id, @payload)
ON CONFLICT (provider, event_id) DO NOTHING
RETURNING id;

-- name: FinishWebhookEvent :exec
-- An event with a problem is not processed: someone must look at it.
UPDATE payment_webhook_events
SET problem = sqlc.narg(problem)::text,
    processed_at = CASE WHEN sqlc.narg(problem)::text IS NULL THEN now() END
WHERE id = @id;

-- name: InsertRefunds :many
-- Everything that was paid, as one refund per order.
INSERT INTO refunds (payment_id, order_id, amount)
SELECT p.id, o.id, o.total FROM payments p JOIN orders o ON o.checkout_id = p.checkout_id
WHERE p.id = @payment_id AND o.total > 0
RETURNING id;

-- name: InsertOrderRefund :one
-- What was paid for one order, with shipping.
INSERT INTO refunds (payment_id, order_id, amount)
SELECT p.id, o.id, o.total FROM orders o JOIN payments p ON p.checkout_id = o.checkout_id
WHERE o.id = @order_id AND p.status = 'succeeded'
RETURNING id;

-- name: GetRefund :one
SELECT r.id, r.status, r.amount, p.provider, COALESCE(p.provider_ref, '')::text AS provider_ref,
       COALESCE(p.method, '')::text AS method
FROM refunds r JOIN payments p ON p.id = r.payment_id
WHERE r.id = @id;

-- name: FinishRefund :exec
UPDATE refunds SET status = 'succeeded' WHERE id = @id;
