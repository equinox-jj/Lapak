-- name: InsertUser :one
-- Returns no row when the email is taken, in any letter case.
INSERT INTO users (email, password_hash, full_name)
VALUES (@email, @password_hash, @full_name)
ON CONFLICT (email) DO NOTHING
RETURNING *;

-- name: AssignPlatformRole :execrows
INSERT INTO user_roles (user_id, role_id)
SELECT @user_id, id FROM roles WHERE code = @role_code AND scope = 'platform';
