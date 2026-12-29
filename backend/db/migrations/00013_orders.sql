-- +goose Up
-- For the order lists.
CREATE INDEX checkouts_user_idx ON checkouts (user_id);
CREATE INDEX orders_store_created_idx ON orders (store_id, created_at DESC, id DESC);

-- For the job that delivers and completes orders.
CREATE INDEX orders_moving_idx ON orders (status) WHERE status IN ('shipped','delivered');

-- For one order with everything that belongs to it.
CREATE INDEX order_status_history_order_idx ON order_status_history (order_id);
CREATE INDEX refunds_order_idx ON refunds (order_id);
CREATE INDEX return_requests_order_idx ON return_requests (order_id);

-- An order is shipped once.
ALTER TABLE shipments ADD CONSTRAINT shipments_order_id_key UNIQUE (order_id);

-- +goose Down
ALTER TABLE shipments DROP CONSTRAINT shipments_order_id_key;
DROP INDEX return_requests_order_idx;
DROP INDEX refunds_order_idx;
DROP INDEX order_status_history_order_idx;
DROP INDEX orders_moving_idx;
DROP INDEX orders_store_created_idx;
DROP INDEX checkouts_user_idx;
