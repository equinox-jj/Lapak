-- +goose Up
-- E-commerce schema (PostgreSQL 15+). Money is BIGINT in the smallest currency unit.
CREATE EXTENSION IF NOT EXISTS citext;
-- gen_random_uuid() is built in.

-- ========== 1. Accounts and dynamic roles ==========
CREATE TABLE users (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  email         citext NOT NULL UNIQUE,
  password_hash text,                          -- NULL for Google-only accounts
  full_name     text NOT NULL,
  phone         text,
  avatar_url    text,
  status        text NOT NULL DEFAULT 'active' CHECK (status IN ('active','suspended','deleted')),
  email_verified_at timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE auth_identities (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id          uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  provider         text NOT NULL,
  provider_user_id text NOT NULL,
  UNIQUE (provider, provider_user_id)
);
CREATE TABLE sessions (
  id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id            uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  refresh_token_hash text NOT NULL UNIQUE,
  device_name        text,
  expires_at         timestamptz NOT NULL,
  revoked_at         timestamptz,
  created_at         timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE verification_tokens (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  purpose    text NOT NULL CHECK (purpose IN ('verify_email','reset_password')),
  token_hash text NOT NULL UNIQUE,
  expires_at timestamptz NOT NULL,
  used_at    timestamptz
);
CREATE TABLE stores (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  owner_id    uuid NOT NULL REFERENCES users,
  name        text NOT NULL,
  slug        text NOT NULL UNIQUE,
  description text,
  logo_url    text,
  status      text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected','suspended')),
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE roles (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code        text NOT NULL UNIQUE,
  name        text NOT NULL,
  scope       text NOT NULL CHECK (scope IN ('platform','store')),
  is_system   boolean NOT NULL DEFAULT false,   -- block deletion of these in your Go code
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE permissions (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code        text NOT NULL UNIQUE,             -- e.g. 'product:write'
  description text
);
CREATE TABLE role_permissions (
  role_id       uuid NOT NULL REFERENCES roles ON DELETE CASCADE,
  permission_id uuid NOT NULL REFERENCES permissions ON DELETE CASCADE,
  PRIMARY KEY (role_id, permission_id)
);
CREATE TABLE user_roles (
  id       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id  uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  role_id  uuid NOT NULL REFERENCES roles ON DELETE RESTRICT,
  store_id uuid REFERENCES stores ON DELETE CASCADE,  -- NULL = platform-wide
  UNIQUE NULLS NOT DISTINCT (user_id, role_id, store_id)
);
CREATE TABLE addresses (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id        uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  label          text,
  recipient_name text NOT NULL,
  phone          text NOT NULL,
  line1          text NOT NULL,
  city           text NOT NULL,
  province       text NOT NULL,
  postal_code    text NOT NULL,
  is_default     boolean NOT NULL DEFAULT false
);
CREATE UNIQUE INDEX one_default_address ON addresses (user_id) WHERE is_default;

-- ========== 2. Catalog and inventory ==========
CREATE TABLE categories (
  id        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  parent_id uuid REFERENCES categories,
  name      text NOT NULL,
  slug      text NOT NULL UNIQUE
);
CREATE TABLE products (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id    uuid NOT NULL REFERENCES stores,
  category_id uuid NOT NULL REFERENCES categories,
  name        text NOT NULL,
  slug        text NOT NULL UNIQUE,
  description text NOT NULL DEFAULT '',
  status      text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','active','archived','blocked')),
  search_tsv  tsvector GENERATED ALWAYS AS (to_tsvector('simple', name || ' ' || description)) STORED,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON products USING gin (search_tsv);
CREATE INDEX ON products (store_id);
CREATE INDEX ON products (category_id, status);
CREATE TABLE product_variants (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  product_id   uuid NOT NULL REFERENCES products ON DELETE CASCADE,
  sku          text NOT NULL UNIQUE,
  attributes   jsonb NOT NULL DEFAULT '{}',     -- {"size":"42","color":"black"}
  price        bigint NOT NULL CHECK (price >= 0),
  weight_grams int NOT NULL DEFAULT 0 CHECK (weight_grams >= 0),
  is_active    boolean NOT NULL DEFAULT true
);
CREATE INDEX ON product_variants (product_id);
CREATE TABLE product_images (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  product_id uuid NOT NULL REFERENCES products ON DELETE CASCADE,
  url        text NOT NULL,
  position   int NOT NULL DEFAULT 0
);
CREATE TABLE inventory (
  variant_id          uuid PRIMARY KEY REFERENCES product_variants ON DELETE CASCADE,
  on_hand             int NOT NULL DEFAULT 0,
  reserved            int NOT NULL DEFAULT 0,
  low_stock_threshold int NOT NULL DEFAULT 5,
  CHECK (on_hand >= 0 AND reserved >= 0 AND reserved <= on_hand)
);
CREATE TABLE stock_movements (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  variant_id uuid NOT NULL REFERENCES product_variants,
  quantity   int NOT NULL,                       -- + in, - out
  reason     text NOT NULL CHECK (reason IN ('restock','sale','return','adjustment')),
  ref_id     uuid,
  created_at timestamptz NOT NULL DEFAULT now()
);

-- ========== 3. Cart, wishlist, vouchers ==========
CREATE TABLE carts (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id    uuid UNIQUE REFERENCES users ON DELETE CASCADE,
  guest_token text UNIQUE,
  updated_at timestamptz NOT NULL DEFAULT now(),
  CHECK (user_id IS NOT NULL OR guest_token IS NOT NULL)
);
CREATE TABLE cart_items (
  cart_id    uuid NOT NULL REFERENCES carts ON DELETE CASCADE,
  variant_id uuid NOT NULL REFERENCES product_variants,
  quantity   int NOT NULL CHECK (quantity > 0),
  PRIMARY KEY (cart_id, variant_id)
);
CREATE TABLE wishlist_items (
  user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  product_id uuid NOT NULL REFERENCES products ON DELETE CASCADE,
  PRIMARY KEY (user_id, product_id)
);
CREATE TABLE vouchers (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id       uuid REFERENCES stores,          -- NULL = platform voucher
  code           citext NOT NULL UNIQUE,
  discount_type  text NOT NULL CHECK (discount_type IN ('percent','fixed')),
  discount_value bigint NOT NULL CHECK (discount_value > 0),
  max_discount   bigint,
  min_spend      bigint NOT NULL DEFAULT 0,
  usage_limit    int,
  used_count     int NOT NULL DEFAULT 0,
  starts_at      timestamptz NOT NULL,
  ends_at        timestamptz NOT NULL,
  CHECK (ends_at > starts_at),
  CHECK (discount_type <> 'percent' OR discount_value <= 100)
);

-- ========== 4. Checkout, orders, payments ==========
-- One checkout = one payment, split into one order per store.
CREATE TABLE checkouts (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id         uuid NOT NULL REFERENCES users,
  status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('draft','pending','paid','expired','cancelled')),
  source          text NOT NULL DEFAULT 'web' CHECK (source IN ('web','mobile','agent')),
  total           bigint NOT NULL CHECK (total >= 0),
  expires_at      timestamptz NOT NULL,
  created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE orders (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  checkout_id      uuid NOT NULL REFERENCES checkouts,
  store_id         uuid NOT NULL REFERENCES stores,
  order_number     text NOT NULL UNIQUE,
  status           text NOT NULL DEFAULT 'awaiting_payment' CHECK (status IN
                   ('awaiting_payment','paid','processing','shipped','delivered','completed','cancelled')),
  shipping_address jsonb NOT NULL,                -- snapshot
  shipping_service text NOT NULL DEFAULT 'regular', -- chosen at checkout
  subtotal         bigint NOT NULL,
  shipping_fee     bigint NOT NULL DEFAULT 0,
  discount         bigint NOT NULL DEFAULT 0,
  total            bigint NOT NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  CHECK (total = subtotal + shipping_fee - discount AND total >= 0)
);
CREATE INDEX ON orders (checkout_id);
CREATE INDEX ON orders (store_id, status, created_at DESC);
CREATE TABLE order_items (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  order_id     uuid NOT NULL REFERENCES orders ON DELETE CASCADE,
  variant_id   uuid NOT NULL REFERENCES product_variants,
  product_name text NOT NULL,                     -- snapshot
  unit_price   bigint NOT NULL,                   -- snapshot
  quantity     int NOT NULL CHECK (quantity > 0)
);
CREATE INDEX ON order_items (order_id);
CREATE TABLE order_status_history (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  order_id   uuid NOT NULL REFERENCES orders ON DELETE CASCADE,
  status     text NOT NULL,
  changed_by uuid REFERENCES users,
  note       text,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE stock_reservations (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  checkout_id uuid NOT NULL REFERENCES checkouts,
  variant_id  uuid NOT NULL REFERENCES product_variants,
  quantity    int NOT NULL CHECK (quantity > 0),
  status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active','consumed','released')),
  expires_at  timestamptz NOT NULL
);
CREATE INDEX ON stock_reservations (expires_at) WHERE status = 'active';
CREATE TABLE voucher_redemptions (
  voucher_id  uuid NOT NULL REFERENCES vouchers,
  checkout_id uuid NOT NULL REFERENCES checkouts,
  user_id     uuid NOT NULL REFERENCES users,
  amount      bigint NOT NULL,
  PRIMARY KEY (voucher_id, checkout_id)
);
CREATE TABLE payments (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  checkout_id  uuid NOT NULL REFERENCES checkouts,
  provider     text NOT NULL,
  provider_ref text,
  method       text,
  amount       bigint NOT NULL CHECK (amount >= 0),
  status       text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','succeeded','failed','expired')),
  paid_at      timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (provider, provider_ref)
);
CREATE UNIQUE INDEX one_success_per_checkout ON payments (checkout_id) WHERE status = 'succeeded';
CREATE TABLE payment_webhook_events (
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  provider     text NOT NULL,
  event_id     text NOT NULL,
  payload      jsonb NOT NULL,
  processed_at timestamptz,
  received_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (provider, event_id)                    -- blocks double processing
);
CREATE TABLE idempotency_keys (
  user_id       uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  key           text NOT NULL,
  request_hash  text NOT NULL,
  status_code   int,
  response_body jsonb,
  created_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, key)
);

-- ========== 5. Shipping, returns, reviews ==========
CREATE TABLE shipments (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  order_id        uuid NOT NULL REFERENCES orders,
  courier         text NOT NULL,
  service         text,
  tracking_number text,
  shipped_at      timestamptz,
  delivered_at    timestamptz
);
CREATE TABLE shipment_events (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  shipment_id uuid NOT NULL REFERENCES shipments ON DELETE CASCADE,
  status      text NOT NULL,
  location    text,
  occurred_at timestamptz NOT NULL
);
CREATE TABLE return_requests (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  order_id    uuid NOT NULL REFERENCES orders,
  user_id     uuid NOT NULL REFERENCES users,
  reason      text NOT NULL,
  status      text NOT NULL DEFAULT 'requested' CHECK (status IN ('requested','approved','rejected','received','refunded')),
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE return_items (
  return_id     uuid NOT NULL REFERENCES return_requests ON DELETE CASCADE,
  order_item_id uuid NOT NULL REFERENCES order_items,
  quantity      int NOT NULL CHECK (quantity > 0),
  PRIMARY KEY (return_id, order_item_id)
);
CREATE TABLE refunds (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  payment_id uuid NOT NULL REFERENCES payments,
  order_id   uuid NOT NULL REFERENCES orders,
  return_id  uuid REFERENCES return_requests,
  amount     bigint NOT NULL CHECK (amount > 0),
  status     text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','succeeded','failed')),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE reviews (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  order_item_id uuid NOT NULL UNIQUE REFERENCES order_items, -- verified buyers only
  user_id       uuid NOT NULL REFERENCES users,
  product_id    uuid NOT NULL REFERENCES products,
  rating        smallint NOT NULL CHECK (rating BETWEEN 1 AND 5),
  comment       text,
  seller_reply  text,
  created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON reviews (product_id, created_at DESC);

-- ========== 6. Chat, notifications, admin ==========
CREATE TABLE conversations (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id    uuid NOT NULL REFERENCES users,
  store_id   uuid NOT NULL REFERENCES stores,
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, store_id)
);
CREATE TABLE messages (
  id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  conversation_id uuid NOT NULL REFERENCES conversations ON DELETE CASCADE,
  sender_id       uuid NOT NULL REFERENCES users,
  body            text NOT NULL,
  read_at         timestamptz,
  created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON messages (conversation_id, id DESC);
CREATE TABLE notifications (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  type       text NOT NULL,
  title      text NOT NULL,
  data       jsonb NOT NULL DEFAULT '{}',
  read_at    timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON notifications (user_id, created_at DESC);
CREATE TABLE device_tokens (
  token    text PRIMARY KEY,
  user_id  uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  platform text NOT NULL CHECK (platform IN ('android','ios','web'))
);
CREATE TABLE banners (
  id        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  image_url text NOT NULL,
  link_url  text,
  position  int NOT NULL DEFAULT 0,
  starts_at timestamptz,
  ends_at   timestamptz
);
CREATE TABLE audit_logs (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  actor_id    uuid REFERENCES users,
  action      text NOT NULL,
  entity_type text NOT NULL,
  entity_id   text NOT NULL,
  changes     jsonb,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE outbox_events (
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  topic        text NOT NULL,
  payload      jsonb NOT NULL,
  published_at timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now()
);

-- ========== 7. Seed roles and permissions ==========
INSERT INTO roles (code, name, scope, is_system) VALUES
  ('customer','Customer','platform',true),
  ('admin','Admin','platform',true),
  ('seller','Seller (owner)','store',true),
  ('store_staff','Store staff','store',false);
INSERT INTO permissions (code) VALUES
  ('order:create'),('order:read_own'),('review:write'),
  ('product:write'),('inventory:write'),('order:fulfill'),('store:manage'),('chat:reply'),
  ('store:approve'),('user:manage'),('role:manage'),('category:manage'),
  ('refund:manage'),('voucher:manage'),('audit:read');
INSERT INTO role_permissions
SELECT r.id, p.id FROM roles r JOIN permissions p ON
     (r.code='customer'    AND p.code IN ('order:create','order:read_own','review:write'))
  OR (r.code='seller'      AND p.code IN ('product:write','inventory:write','order:fulfill','store:manage','chat:reply','voucher:manage'))
  OR (r.code='store_staff' AND p.code IN ('inventory:write','order:fulfill','chat:reply'))
  OR (r.code='admin'       AND p.code IN ('store:approve','user:manage','role:manage','category:manage','refund:manage','voucher:manage','audit:read'));
-- ========== 8. Agent access, preferences, limits ==========
CREATE TABLE agent_tokens (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  name       text NOT NULL,                    -- which assistant
  token_hash text NOT NULL UNIQUE,
  scopes     text[] NOT NULL DEFAULT '{catalog:read}',  -- e.g. cart:write, checkout:draft
  expires_at timestamptz NOT NULL,
  revoked_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE notification_preferences (
  user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  type    text NOT NULL,
  channel text NOT NULL CHECK (channel IN ('push','email','in_app')),
  enabled boolean NOT NULL DEFAULT true,
  PRIMARY KEY (user_id, type, channel)
);
ALTER TABLE vouchers ADD COLUMN per_user_limit int NOT NULL DEFAULT 1 CHECK (per_user_limit > 0);
INSERT INTO permissions (code) VALUES ('product:moderate'),('banner:manage');
INSERT INTO role_permissions
SELECT r.id, p.id FROM roles r JOIN permissions p ON p.code IN ('product:moderate','banner:manage')
WHERE r.code = 'admin';

-- +goose Down
DROP TABLE
  notification_preferences,
  agent_tokens,
  outbox_events,
  audit_logs,
  banners,
  device_tokens,
  notifications,
  messages,
  conversations,
  reviews,
  refunds,
  return_items,
  return_requests,
  shipment_events,
  shipments,
  idempotency_keys,
  payment_webhook_events,
  payments,
  voucher_redemptions,
  stock_reservations,
  order_status_history,
  order_items,
  orders,
  checkouts,
  vouchers,
  wishlist_items,
  cart_items,
  carts,
  stock_movements,
  inventory,
  product_images,
  product_variants,
  products,
  categories,
  addresses,
  user_roles,
  role_permissions,
  permissions,
  roles,
  stores,
  verification_tokens,
  sessions,
  auth_identities,
  users
CASCADE;
DROP EXTENSION citext;
