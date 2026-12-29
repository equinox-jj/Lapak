-- name: InsertStore :one
INSERT INTO stores (owner_id, name, slug, description)
VALUES (@owner_id, @name, @slug, NULLIF(@description::text, ''))
RETURNING *;

-- name: GetStore :one
SELECT * FROM stores WHERE id = @id;

-- name: GetApprovedStore :one
SELECT * FROM stores WHERE slug = @slug AND status = 'approved';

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
UPDATE stores SET status = 'pending', status_reason = NULL
WHERE id = @id AND status = 'rejected'
RETURNING *;

-- name: ListStores :many
-- Oldest first. The cursor is the last store of the previous page.
SELECT s.* FROM stores s
WHERE (sqlc.narg(status)::text IS NULL OR s.status = sqlc.narg(status))
  AND (sqlc.narg(after_id)::uuid IS NULL
       OR (s.created_at, s.id) > (SELECT a.created_at, a.id FROM stores a WHERE a.id = sqlc.narg(after_id)))
ORDER BY s.created_at, s.id
LIMIT @max_rows::bigint;

-- name: SetStoreStatus :one
-- Returns no row unless the store has the old status. An empty reason removes
-- the previous one.
UPDATE stores SET status = @new_status, status_reason = NULLIF(@reason::text, '')
WHERE id = @id AND status = @old_status
RETURNING *;

-- name: GetStoreOfOwner :one
SELECT s.id FROM stores s JOIN users u ON u.id = s.owner_id WHERE u.email = @email;
