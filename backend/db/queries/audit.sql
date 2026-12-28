-- name: InsertAuditLog :exec
INSERT INTO audit_logs (actor_id, action, entity_type, entity_id, changes)
VALUES (@actor_id, @action, @entity_type, @entity_id, @changes);

-- name: ListAuditLogs :many
SELECT a.id, a.actor_id, u.full_name AS actor_name, a.action, a.entity_type, a.entity_id, a.changes, a.created_at
FROM audit_logs a LEFT JOIN users u ON u.id = a.actor_id
WHERE (sqlc.narg(actor_id)::uuid IS NULL OR a.actor_id = sqlc.narg(actor_id))
  AND (sqlc.narg(entity_type)::text IS NULL OR a.entity_type = sqlc.narg(entity_type))
  AND (sqlc.narg(entity_id)::text IS NULL OR a.entity_id = sqlc.narg(entity_id))
  AND (sqlc.narg(before_id)::bigint IS NULL OR a.id < sqlc.narg(before_id))
ORDER BY a.id DESC
LIMIT @max_rows::bigint;
