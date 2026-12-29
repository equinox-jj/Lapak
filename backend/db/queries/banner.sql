-- name: ListActiveBanners :many
SELECT * FROM banners
WHERE (starts_at IS NULL OR starts_at <= now()) AND (ends_at IS NULL OR ends_at > now())
ORDER BY position, id
LIMIT @max_rows::bigint;

-- name: ListBanners :many
-- The cursor is the last banner of the previous page.
SELECT n.* FROM banners n
WHERE sqlc.narg(after_id)::uuid IS NULL
   OR (n.position, n.id) > (SELECT a.position, a.id FROM banners a WHERE a.id = sqlc.narg(after_id))
ORDER BY n.position, n.id
LIMIT @max_rows::bigint;

-- name: InsertBanner :one
INSERT INTO banners (image_url, link_url, position, starts_at, ends_at)
VALUES (@image_url, sqlc.narg(link_url), @position, sqlc.narg(starts_at), sqlc.narg(ends_at))
RETURNING *;

-- name: DeleteBanner :one
DELETE FROM banners WHERE id = @id RETURNING *;
