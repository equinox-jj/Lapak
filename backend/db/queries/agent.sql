-- name: InsertAgentToken :one
INSERT INTO agent_tokens (user_id, name, token_hash, scopes, expires_at)
VALUES (@user_id, @name, @token_hash, @scopes, now() + make_interval(days => @days::int))
RETURNING *;

-- name: ListAgentTokens :many
SELECT * FROM agent_tokens
WHERE user_id = @user_id AND revoked_at IS NULL AND expires_at > now()
ORDER BY created_at DESC, id;

-- name: GetAgentToken :one
SELECT t.user_id, t.scopes, u.status AS user_status,
       (t.revoked_at IS NULL AND t.expires_at > now())::boolean AS active
FROM agent_tokens t JOIN users u ON u.id = t.user_id
WHERE t.token_hash = @token_hash;

-- name: RevokeAgentToken :execrows
UPDATE agent_tokens SET revoked_at = now()
WHERE id = @id AND user_id = @user_id AND revoked_at IS NULL AND expires_at > now();
