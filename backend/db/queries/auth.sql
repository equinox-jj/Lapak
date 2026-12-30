-- name: InsertUser :one
-- Returns no row when the email is taken, in any letter case.
INSERT INTO users (email, password_hash, full_name)
VALUES (@email, @password_hash, @full_name)
ON CONFLICT (email) DO NOTHING
RETURNING *;

-- name: AssignPlatformRole :execrows
INSERT INTO user_roles (user_id, role_id)
SELECT @user_id, id FROM roles WHERE code = @role_code AND scope = 'platform';

-- name: GetActiveUser :one
SELECT * FROM users WHERE id = @id AND status = 'active';

-- name: InsertVerificationToken :exec
INSERT INTO verification_tokens (user_id, purpose, token_hash, expires_at)
VALUES (@user_id, @purpose, @token_hash, @expires_at);

-- name: UseVerificationToken :one
-- Returns no row when the token is unknown, used or expired.
UPDATE verification_tokens SET used_at = now()
WHERE token_hash = @token_hash AND purpose = @purpose AND used_at IS NULL AND expires_at > now()
RETURNING user_id;

-- name: SetEmailVerified :exec
UPDATE users SET email_verified_at = now(), updated_at = now()
WHERE id = @id AND email_verified_at IS NULL;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = @email;

-- name: InsertPasswordSession :execrows
-- Inserts nothing if the password or status changed since it was checked. FOR SHARE
-- waits for a reset or suspension in progress, so those always end every session.
INSERT INTO sessions (id, user_id, refresh_token_hash, device_name, expires_at)
SELECT @id, u.id, @refresh_token_hash, sqlc.narg(device_name), @expires_at
FROM users u WHERE u.id = @user_id AND u.password_hash = @password_hash::text AND u.status = 'active'
FOR SHARE;

-- name: GetSession :one
SELECT s.id, s.user_id, s.refresh_token_hash, u.status AS user_status,
       (s.revoked_at IS NULL AND s.expires_at > now())::boolean AS active
FROM sessions s JOIN users u ON u.id = s.user_id
WHERE s.id = @id;

-- name: LockSession :one
-- Same columns as GetSession. Locking makes concurrent refreshes take turns.
SELECT s.id, s.user_id, s.refresh_token_hash, u.status AS user_status,
       (s.revoked_at IS NULL AND s.expires_at > now())::boolean AS active
FROM sessions s JOIN users u ON u.id = s.user_id
WHERE s.id = @id
FOR UPDATE OF s;

-- name: RotateSession :exec
UPDATE sessions SET refresh_token_hash = @refresh_token_hash, expires_at = @expires_at WHERE id = @id;

-- name: RevokeSession :exec
UPDATE sessions SET revoked_at = now() WHERE id = @id AND revoked_at IS NULL;

-- name: SetPassword :exec
UPDATE users SET password_hash = @password_hash::text, updated_at = now() WHERE id = @id;

-- name: RevokeUserSessions :exec
UPDATE sessions SET revoked_at = now() WHERE user_id = @user_id AND revoked_at IS NULL;

-- name: ExpireVerificationTokens :exec
UPDATE verification_tokens SET expires_at = now()
WHERE user_id = @user_id AND purpose = @purpose AND used_at IS NULL AND expires_at > now();

-- name: UpdateProfile :exec
-- NULL keeps a value. An empty phone or avatar URL removes it.
UPDATE users
SET full_name = COALESCE(sqlc.narg(full_name), full_name),
    phone = NULLIF(COALESCE(sqlc.narg(phone), phone), ''),
    avatar_url = NULLIF(COALESCE(sqlc.narg(avatar_url), avatar_url), ''),
    updated_at = now()
WHERE id = @id;

-- name: ListUserRoles :many
SELECT r.code, r.name, ur.store_id,
       COALESCE(array_agg(p.code ORDER BY p.code) FILTER (WHERE p.code IS NOT NULL), '{}')::text[] AS permissions
FROM user_roles ur
JOIN roles r ON r.id = ur.role_id
LEFT JOIN role_permissions rp ON rp.role_id = r.id
LEFT JOIN permissions p ON p.id = rp.permission_id
WHERE ur.user_id = @user_id
GROUP BY ur.id, r.id
ORDER BY ur.store_id NULLS FIRST, r.code;

-- name: ListActiveSessions :many
SELECT id, device_name, created_at FROM sessions
WHERE user_id = @user_id AND revoked_at IS NULL AND expires_at > now()
ORDER BY created_at DESC, id;

-- name: RevokeOwnSession :execrows
UPDATE sessions SET revoked_at = now()
WHERE id = @id AND user_id = @user_id AND revoked_at IS NULL AND expires_at > now();

-- name: LockGoogleUser :one
-- FOR SHARE makes a reset or suspension wait, so those always end every session.
SELECT u.* FROM users u JOIN auth_identities i ON i.user_id = u.id
WHERE i.provider = 'google' AND i.provider_user_id = @subject
FOR SHARE OF u;

-- name: LockUserByEmail :one
SELECT * FROM users WHERE email = @email FOR UPDATE;

-- name: LinkGoogle :exec
-- Does nothing when a sign-in at the same moment linked it.
INSERT INTO auth_identities (user_id, provider, provider_user_id) VALUES (@user_id, 'google', @subject)
ON CONFLICT (provider, provider_user_id) DO NOTHING;

-- name: InsertSession :exec
INSERT INTO sessions (id, user_id, refresh_token_hash, device_name, expires_at)
VALUES (@id, @user_id, @refresh_token_hash, sqlc.narg(device_name), @expires_at);

-- name: RemovePassword :exec
UPDATE users SET password_hash = NULL, updated_at = now() WHERE id = @id;
