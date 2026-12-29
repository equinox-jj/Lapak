-- +goose Up
CREATE INDEX notifications_unread_idx ON notifications (user_id, created_at DESC) WHERE read_at IS NULL;

-- For finding the people of a store.
CREATE INDEX user_roles_store_idx ON user_roles (store_id);

-- +goose Down
DROP INDEX user_roles_store_idx;
DROP INDEX notifications_unread_idx;
