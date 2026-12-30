-- +goose Up
-- The lowest price of the active variants, so that the catalog can filter and
-- sort by it. NULL without an active variant.
ALTER TABLE products ADD COLUMN min_price bigint;
UPDATE products p
SET min_price = (SELECT min(v.price) FROM product_variants v WHERE v.product_id = p.id AND v.is_active);

CREATE INDEX products_active_created_at_idx ON products (created_at, id) WHERE status = 'active';
CREATE INDEX products_active_min_price_idx ON products (min_price, id) WHERE status = 'active';
CREATE INDEX products_active_name_idx ON products USING gin (to_tsvector('simple', name)) WHERE status = 'active';
CREATE INDEX product_images_product_id_position_idx ON product_images (product_id, position);

-- +goose Down
DROP INDEX product_images_product_id_position_idx;
DROP INDEX products_active_name_idx;
DROP INDEX products_active_min_price_idx;
DROP INDEX products_active_created_at_idx;
ALTER TABLE products DROP COLUMN min_price;
