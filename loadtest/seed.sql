-- 100 stores with 1,000 products each, and 100 buyers with a full cart. The same
-- data every time. Runs once, on an empty database.
\set ON_ERROR_STOP on
BEGIN;
SET seed = 0.42;

-- Everyone has the password "load-test-password".
INSERT INTO users (email, password_hash, full_name, email_verified_at)
SELECT kind || n || '@load.test', '$argon2id$v=19$m=19456,t=2,p=1$sqPcQGWd7xahfdblSJxotg$CQJ4rg9foQSkac3rVP0Ux6n4uSFBqyUxo4aP+PGwn74', initcap(kind) || ' ' || n, now()
FROM unnest(ARRAY['seller','buyer']) kind, generate_series(1, 100) n;

INSERT INTO user_roles (user_id, role_id)
SELECT u.id, r.id FROM users u, roles r WHERE u.email LIKE '%@load.test' AND r.code = 'customer';

INSERT INTO stores (owner_id, name, slug, status)
SELECT id, 'Toko ' || full_name, 'load-' || split_part(email::text, '@', 1), 'approved'
FROM users WHERE email LIKE 'seller%@load.test';

INSERT INTO categories (name, slug) SELECT 'Load ' || n, 'load-' || n FROM generate_series(1, 20) n;

-- 20 x 40 names, so a noun finds 2,500 products and an adjective 5,000.
INSERT INTO products (store_id, category_id, name, slug, description, status, created_at, min_price)
SELECT s.ids[1 + n % 100], c.ids[1 + (n / 800) % 20],
       initcap(a.words[1 + (n / 40) % 20] || ' ' || w.words[1 + n % 40]) || ' ' || n,
       'load-' || n,
       (SELECT string_agg(word, ' ')
        FROM (SELECT d.words[1 + floor(random() * 30)::int] AS word FROM generate_series(1, 25 + n % 2)) picked),
       CASE WHEN n % 20 = 0 THEN 'archived' ELSE 'active' END,
       now() - random() * interval '365 days', 0
FROM generate_series(1, 100000) n,
     (SELECT array_agg(id ORDER BY slug) ids FROM stores WHERE slug LIKE 'load-%') s,
     (SELECT array_agg(id ORDER BY slug) ids FROM categories WHERE slug LIKE 'load-%') c,
     (SELECT string_to_array('blue red green black white small large classic modern vintage wooden woven cotton leather '
        'ceramic light warm soft bright simple', ' ') words) a,
     (SELECT string_to_array('shoes bag lamp chair table shirt jacket hat scarf belt watch ring mug plate bowl vase '
        'candle pillow blanket rug mirror clock basket box tray bottle notebook pen toy puzzle guitar drum kite tent '
        'rope lantern sandals socks gloves apron', ' ') words) w,
     (SELECT string_to_array('made by hand in our workshop with care from local material that lasts for years and '
        'ships within two days please ask about other sizes or colors before ordering thank you', ' ') words) d;

-- One to three variants each.
INSERT INTO product_variants (product_id, sku, attributes, price, weight_grams)
SELECT p.id, p.slug || '-' || v, jsonb_build_object('size', v::text), 10000 + floor(random() * 500)::int * 1000, 200 + v * 100
FROM products p, generate_series(1, 3) v
WHERE p.slug LIKE 'load-%' AND v <= 1 + substr(p.slug, 6)::int % 3;

UPDATE products p SET min_price = v.price
FROM (SELECT product_id, min(price) AS price FROM product_variants GROUP BY product_id) v
WHERE v.product_id = p.id AND p.slug LIKE 'load-%';

INSERT INTO inventory (variant_id, on_hand)
SELECT id, 1000000 FROM product_variants WHERE sku LIKE 'load-%' ON CONFLICT DO NOTHING;

INSERT INTO product_images (product_id, object_key, position)
SELECT id, 'products/' || slug || '.jpg', 0 FROM products WHERE slug LIKE 'load-%';

INSERT INTO addresses (user_id, recipient_name, phone, line1, city, province, postal_code, is_default)
SELECT id, full_name, '+628123456789', 'Jalan Load 1', 'Bandung', 'Jawa Barat', '40111', true
FROM users WHERE email LIKE 'buyer%@load.test';

-- Three items from three stores. Neighbours share items, so checkouts also wait
-- for each other's stock.
INSERT INTO carts (user_id) SELECT id FROM users WHERE email LIKE 'buyer%@load.test';
INSERT INTO cart_items (cart_id, variant_id, quantity)
SELECT c.id, v.id, 1 + i
FROM carts c
JOIN users u ON u.id = c.user_id
CROSS JOIN generate_series(0, 2) i
JOIN product_variants v ON v.sku = 'load-' || (1 + (substr(split_part(u.email::text, '@', 1), 6)::int + i) % 19) || '-1'
WHERE u.email LIKE 'buyer%@load.test';

-- Buyers order the same cart again and again, which is allowed only 5 times in 24
-- hours without paying. This makes cancelled checkouts look older.
CREATE FUNCTION load_age_checkout() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  NEW.expires_at := now() - interval '25 hours';
  RETURN NEW;
END $$;
CREATE TRIGGER load_age_checkout BEFORE UPDATE ON checkouts
FOR EACH ROW WHEN (NEW.status = 'cancelled') EXECUTE FUNCTION load_age_checkout();
COMMIT;

VACUUM ANALYZE;
