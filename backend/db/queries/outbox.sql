-- name: InsertOutboxEvent :exec
-- Call in the same transaction as the change the event describes.
INSERT INTO outbox_events (topic, payload) VALUES (@topic, @payload);
