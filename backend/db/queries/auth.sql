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
