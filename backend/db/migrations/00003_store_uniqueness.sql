-- +goose Up
-- One store per user in version 1 (BR-CAT-1), and no two with the same name.
CREATE UNIQUE INDEX stores_owner_id_key ON stores (owner_id);
CREATE UNIQUE INDEX stores_name_key ON stores (lower(name));

-- +goose Down
DROP INDEX stores_name_key;
DROP INDEX stores_owner_id_key;
