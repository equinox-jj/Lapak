-- +goose Up
-- The key in storage instead of a whole URL, so that the address can change. An
-- image belongs to one product.
ALTER TABLE product_images RENAME COLUMN url TO object_key;
CREATE UNIQUE INDEX product_images_object_key_key ON product_images (object_key);

-- +goose Down
DROP INDEX product_images_object_key_key;
ALTER TABLE product_images RENAME COLUMN object_key TO url;
