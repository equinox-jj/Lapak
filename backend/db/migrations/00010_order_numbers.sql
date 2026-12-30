-- +goose Up
-- The last part of order numbers. It never starts again, because a daily counter
-- would make checkouts wait for each other.
CREATE SEQUENCE order_number_seq;

-- +goose Down
DROP SEQUENCE order_number_seq;
