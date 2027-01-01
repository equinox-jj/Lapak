-- name: InsertNotifications :exec
-- One for each user who did not turn this type off in the app.
INSERT INTO notifications (user_id, type, title, data)
SELECT u.id, @type, @title, @data FROM users u
WHERE u.id = ANY(@user_ids::uuid[]) AND u.status = 'active'
  AND NOT EXISTS (SELECT FROM notification_preferences p
                  WHERE p.user_id = u.id AND p.type = @type AND p.channel = 'in_app' AND NOT p.enabled);

-- name: GetEmailRecipient :one
-- Returns no row when the user should not get this type by email.
SELECT u.email, u.full_name FROM users u
WHERE u.id = @user_id AND u.status = 'active' AND u.email_verified_at IS NOT NULL
  AND NOT EXISTS (SELECT FROM notification_preferences p
                  WHERE p.user_id = u.id AND p.type = @type AND p.channel = 'email' AND NOT p.enabled);

-- name: ListNotifications :many
-- The cursor is the last one of the previous page.
SELECT id, type, title, data, read_at, created_at FROM notifications n
WHERE n.user_id = @user_id AND (NOT @only_unread::bool OR n.read_at IS NULL)
  AND (sqlc.narg(before_id)::uuid IS NULL
       OR (n.created_at, n.id) < (SELECT b.created_at, b.id FROM notifications b WHERE b.id = sqlc.narg(before_id)))
ORDER BY n.created_at DESC, n.id DESC
LIMIT @max_rows::bigint;

-- name: ReadNotification :execrows
UPDATE notifications SET read_at = COALESCE(read_at, now()) WHERE id = @id AND user_id = @user_id;

-- name: ListNotificationPreferences :many
-- Only what the user changed.
SELECT type, channel, enabled FROM notification_preferences WHERE user_id = @user_id;

-- name: SetNotificationPreference :exec
INSERT INTO notification_preferences (user_id, type, channel, enabled) VALUES (@user_id, @type, @channel, @enabled)
ON CONFLICT (user_id, type, channel) DO UPDATE SET enabled = EXCLUDED.enabled;

-- name: ListStoreMembers :many
-- Those who may do something in the store.
SELECT DISTINCT ur.user_id FROM user_roles ur
JOIN role_permissions rp ON rp.role_id = ur.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE ur.store_id = @store_id::uuid AND p.code = @permission;

-- name: GetOrderNews :one
SELECT o.order_number, o.store_id, c.user_id, s.name AS store_name
FROM orders o
JOIN checkouts c ON c.id = o.checkout_id
JOIN stores s ON s.id = o.store_id
WHERE o.id = @id;

-- name: ListCheckoutNews :many
SELECT id, order_number, store_id FROM orders WHERE checkout_id = @checkout_id ORDER BY order_number;

-- name: GetVariantNews :one
SELECT v.sku, p.name AS product_name, p.store_id
FROM product_variants v JOIN products p ON p.id = v.product_id
WHERE v.id = @id;

-- name: ForgetPushToken :exec
-- Another user can sign in on the same phone, which keeps its token.
DELETE FROM device_tokens WHERE token = @token AND session_id <> @session_id;

-- name: SetPushToken :exec
INSERT INTO device_tokens (session_id, token, platform) VALUES (@session_id, @token, @platform)
ON CONFLICT (session_id) DO UPDATE SET token = EXCLUDED.token, platform = EXCLUDED.platform;

-- name: ListPushSessions :many
-- The signed-in phones of these users.
SELECT s.id FROM device_tokens d JOIN sessions s ON s.id = d.session_id
WHERE s.user_id = ANY(@user_ids::uuid[]) AND s.revoked_at IS NULL AND s.expires_at > now();

-- name: GetPushToken :one
-- Returns no row when the phone should not get this type by push.
SELECT d.token FROM device_tokens d
JOIN sessions s ON s.id = d.session_id
JOIN users u ON u.id = s.user_id
WHERE s.id = @session_id AND s.revoked_at IS NULL AND s.expires_at > now() AND u.status = 'active'
  AND NOT EXISTS (SELECT FROM notification_preferences p
                  WHERE p.user_id = u.id AND p.type = @type AND p.channel = 'push' AND NOT p.enabled);

-- name: DeletePushToken :exec
DELETE FROM device_tokens WHERE token = @token;
