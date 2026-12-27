-- name: IsSchemaReady :one
-- True once the first migration has created and seeded the system roles.
SELECT EXISTS (SELECT 1 FROM roles WHERE is_system);
