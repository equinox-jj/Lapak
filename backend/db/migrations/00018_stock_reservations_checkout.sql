-- +goose Up
-- For what a user's checkouts hold, and for closing the reservations of a checkout.
CREATE INDEX stock_reservations_checkout_idx ON stock_reservations (checkout_id);

-- +goose Down
DROP INDEX stock_reservations_checkout_idx;
