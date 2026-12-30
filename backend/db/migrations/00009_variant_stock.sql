-- +goose Up
-- Every variant has a stock row from now on, so that changing stock is always one
-- update.
INSERT INTO inventory (variant_id) SELECT id FROM product_variants ON CONFLICT DO NOTHING;

-- +goose Down
-- The rows stay: they mean the same as having none.
SELECT 1;
