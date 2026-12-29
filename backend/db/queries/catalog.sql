-- name: ListCategories :many
SELECT * FROM categories ORDER BY lower(name), id;

-- name: LockCategories :exec
-- Makes changes to the tree take turns. Reading it and adding products go on.
LOCK TABLE categories IN SHARE ROW EXCLUSIVE MODE;

-- name: InsertCategory :one
-- Returns no row when the slug is taken.
INSERT INTO categories (parent_id, name, slug) VALUES (@parent_id, @name, @slug)
ON CONFLICT (slug) DO NOTHING
RETURNING *;

-- name: UpdateCategory :exec
UPDATE categories SET parent_id = @parent_id, name = @name WHERE id = @id;

-- name: DeleteCategory :exec
DELETE FROM categories WHERE id = @id;
