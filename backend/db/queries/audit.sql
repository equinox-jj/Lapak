-- name: InsertAuditLog :exec
INSERT INTO audit_logs (actor_id, action, entity_type, entity_id, changes)
VALUES (@actor_id, @action, @entity_type, @entity_id, @changes);
