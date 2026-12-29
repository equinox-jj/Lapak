-- name: ListUserPermissions :many
SELECT DISTINCT ur.store_id, p.code
FROM user_roles ur
JOIN role_permissions rp ON rp.role_id = ur.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE ur.user_id = @user_id;

-- name: ListPermissions :many
SELECT * FROM permissions ORDER BY code;

-- name: ListRoles :many
SELECT r.id, r.code, r.name, r.scope, r.is_system,
       ARRAY(SELECT p.code FROM role_permissions rp JOIN permissions p ON p.id = rp.permission_id
             WHERE rp.role_id = r.id ORDER BY p.code)::text[] AS permissions
FROM roles r
ORDER BY r.is_system DESC, r.name, r.code;

-- name: LockRole :one
-- Same columns as ListRoles. FOR UPDATE also stops new assignments of the role.
SELECT r.id, r.code, r.name, r.scope, r.is_system,
       ARRAY(SELECT p.code FROM role_permissions rp JOIN permissions p ON p.id = rp.permission_id
             WHERE rp.role_id = r.id ORDER BY p.code)::text[] AS permissions
FROM roles r
WHERE r.id = @id
FOR UPDATE OF r;

-- name: InsertRole :one
-- Returns no row when the code is taken.
INSERT INTO roles (code, name, scope) VALUES (@code, @name, @scope)
ON CONFLICT (code) DO NOTHING
RETURNING id;

-- name: SetRoleName :exec
UPDATE roles SET name = @name WHERE id = @id;

-- name: ClearRolePermissions :exec
DELETE FROM role_permissions WHERE role_id = @role_id;

-- name: AddRolePermissions :exec
INSERT INTO role_permissions (role_id, permission_id)
SELECT @role_id, id FROM permissions WHERE code = ANY(@codes::text[]);

-- name: IsRoleInUse :one
SELECT EXISTS (SELECT FROM user_roles WHERE role_id = @role_id);

-- name: DeleteRole :exec
DELETE FROM roles WHERE id = @id;

-- name: LockRoleManagers :exec
-- Makes changes that could remove the last role manager take turns.
SELECT FROM permissions WHERE code = 'role:manage' FOR NO KEY UPDATE;

-- name: HasRoleManager :one
SELECT EXISTS (
  SELECT FROM user_roles ur
  JOIN users u ON u.id = ur.user_id
  JOIN role_permissions rp ON rp.role_id = ur.role_id
  JOIN permissions p ON p.id = rp.permission_id
  WHERE p.code = 'role:manage' AND ur.store_id IS NULL AND u.status = 'active'
);

-- name: UserExists :one
SELECT EXISTS (SELECT FROM users WHERE id = @id AND status <> 'deleted');

-- name: StoreExists :one
SELECT EXISTS (SELECT FROM stores WHERE id = @id);

-- name: ListAssignments :many
SELECT ur.id, ur.user_id, ur.role_id, r.code AS role_code, r.name AS role_name, ur.store_id
FROM user_roles ur JOIN roles r ON r.id = ur.role_id
WHERE ur.user_id = @user_id
ORDER BY ur.store_id NULLS FIRST, r.code;

-- name: InsertUserRole :one
-- Returns no row when the user already has the role there.
INSERT INTO user_roles (user_id, role_id, store_id)
VALUES (@user_id, @role_id, @store_id)
ON CONFLICT (user_id, role_id, store_id) DO NOTHING
RETURNING id;

-- name: DeleteUserRole :one
DELETE FROM user_roles ur
WHERE ur.id = @id AND ur.user_id = @user_id
RETURNING (SELECT r.code FROM roles r WHERE r.id = ur.role_id)::text AS code, ur.store_id;

-- name: AssignSeller :execrows
-- Changes nothing when the user already has the role there.
INSERT INTO user_roles (user_id, role_id, store_id)
SELECT @user_id, id, @store_id::uuid FROM roles WHERE code = 'seller'
ON CONFLICT (user_id, role_id, store_id) DO NOTHING;
