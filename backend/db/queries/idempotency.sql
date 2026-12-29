-- name: ClaimIdempotencyKey :execrows
-- Changes no row when the key was used in the last 24 hours. Waits for another
-- transaction that is using it.
INSERT INTO idempotency_keys (user_id, key, request_hash) VALUES (@user_id, @key, @request_hash)
ON CONFLICT (user_id, key) DO UPDATE
SET request_hash = EXCLUDED.request_hash, status_code = NULL, response_body = NULL, created_at = now()
WHERE idempotency_keys.created_at < now() - interval '24 hours';

-- name: GetIdempotentResponse :one
SELECT request_hash, status_code, response_body FROM idempotency_keys WHERE user_id = @user_id AND key = @key;

-- name: SaveIdempotentResponse :exec
UPDATE idempotency_keys SET status_code = @status_code::int, response_body = @response_body::jsonb
WHERE user_id = @user_id AND key = @key;

-- name: DeleteOldIdempotencyKeys :execrows
DELETE FROM idempotency_keys WHERE created_at < now() - interval '24 hours';
