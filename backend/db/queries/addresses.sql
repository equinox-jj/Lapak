-- name: LockUser :exec
-- Makes changes to one user's addresses take turns, and so do their checkouts.
SELECT id FROM users WHERE id = @id FOR NO KEY UPDATE;

-- name: ListAddresses :many
SELECT * FROM addresses WHERE user_id = @user_id
ORDER BY is_default DESC, lower(label) NULLS LAST, lower(recipient_name), id;

-- name: GetAddress :one
SELECT * FROM addresses WHERE id = @id AND user_id = @user_id;

-- name: ClearDefaultAddress :exec
UPDATE addresses SET is_default = false WHERE user_id = @user_id AND is_default;

-- name: InsertAddress :one
INSERT INTO addresses (user_id, label, recipient_name, phone, line1, city, province, postal_code, is_default)
VALUES (@user_id, @label, @recipient_name, @phone, @line1, @city, @province, @postal_code, @is_default)
RETURNING *;

-- name: UpdateAddress :one
UPDATE addresses
SET label = @label, recipient_name = @recipient_name, phone = @phone, line1 = @line1,
    city = @city, province = @province, postal_code = @postal_code, is_default = @is_default
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: DeleteAddress :execrows
DELETE FROM addresses WHERE id = @id AND user_id = @user_id;
