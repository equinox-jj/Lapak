-- name: InsertStore :one
INSERT INTO stores (owner_id, name, slug, description)
VALUES (@owner_id, @name, @slug, NULLIF(@description::text, ''))
RETURNING *;

-- name: GetStore :one
SELECT * FROM stores WHERE id = @id;

-- name: ListUserStores :many
-- Stores the user owns or has a role in.
SELECT s.* FROM stores s
WHERE s.owner_id = @user_id
   OR EXISTS (SELECT FROM user_roles ur WHERE ur.store_id = s.id AND ur.user_id = @user_id)
ORDER BY s.name, s.id;

-- name: UpdateStore :one
-- NULL keeps a value. An empty description or logo removes it. The slug follows
-- the name until approval; after that people may have shared the link.
UPDATE stores
SET name = COALESCE(sqlc.narg(name), name),
    slug = CASE WHEN status IN ('pending', 'rejected') THEN COALESCE(sqlc.narg(slug), slug) ELSE slug END,
    description = NULLIF(COALESCE(sqlc.narg(description), description), ''),
    logo_url = NULLIF(COALESCE(sqlc.narg(logo_url), logo_url), '')
WHERE id = @id
RETURNING *;

-- name: ResubmitStore :one
-- Returns no row unless the store is rejected.
UPDATE stores SET status = 'pending' WHERE id = @id AND status = 'rejected' RETURNING *;
