-- +goose Up
-- Categories with the same parent have different names, also at the top level.
CREATE UNIQUE INDEX categories_parent_id_name_key ON categories (parent_id, lower(name)) NULLS NOT DISTINCT;

-- +goose Down
DROP INDEX categories_parent_id_name_key;
