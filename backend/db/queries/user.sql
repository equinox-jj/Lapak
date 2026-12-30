-- name: ListUsers :many
-- The cursor is the last user of the previous page.
SELECT u.id, u.email, u.full_name, u.email_verified_at, u.status, u.created_at
FROM users u
WHERE u.status <> 'deleted'
  AND (sqlc.narg(q)::text IS NULL
       OR strpos(lower(u.full_name), lower(sqlc.narg(q))) > 0
       OR strpos(lower(u.email::text), lower(sqlc.narg(q))) > 0)
  AND (sqlc.narg(before_id)::uuid IS NULL
       OR (u.created_at, u.id) < (SELECT b.created_at, b.id FROM users b WHERE b.id = sqlc.narg(before_id)))
ORDER BY u.created_at DESC, u.id DESC
LIMIT @max_rows::bigint;

-- name: LockUserAccount :one
-- Same columns as ListUsers.
SELECT u.id, u.email, u.full_name, u.email_verified_at, u.status, u.created_at
FROM users u
WHERE u.id = @id AND u.status <> 'deleted'
FOR NO KEY UPDATE;

-- name: SetUserStatus :exec
UPDATE users SET status = @status, updated_at = now() WHERE id = @id;

-- name: RevokeAgentTokens :exec
UPDATE agent_tokens SET revoked_at = now() WHERE user_id = @user_id AND revoked_at IS NULL;
