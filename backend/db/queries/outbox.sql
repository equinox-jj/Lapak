-- name: InsertOutboxEvent :exec
-- Call in the same transaction as the change the event describes.
INSERT INTO outbox_events (topic, payload) VALUES (@topic, @payload);

-- name: ClaimOutboxEvent :one
-- Schedules the next attempt before this one runs, so a crash is retried too.
-- Waits 30 seconds after the first attempt and doubles, up to an hour.
UPDATE outbox_events
SET attempts = attempts + 1,
    next_attempt_at = now() + least(interval '30 seconds' * power(2, attempts), interval '1 hour')
WHERE id = (
  SELECT e.id FROM outbox_events e
  WHERE e.published_at IS NULL AND e.next_attempt_at <= now()
    AND e.attempts < @max_attempts AND e.topic = ANY(@topics::text[])
  ORDER BY e.id
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
RETURNING id, topic, payload, attempts, created_at;

-- name: FinishOutboxEvent :execrows
UPDATE outbox_events SET published_at = now() WHERE id = @id AND published_at IS NULL;

-- name: MarkOutboxEventPublished :exec
UPDATE outbox_events SET published_at = now() WHERE id = @id;
