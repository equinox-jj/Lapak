//go:build integration

package main

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

type roleClient struct {
	*client
	token string
}

// newRoleClient signs in a user who also has the role with this code.
func newRoleClient(t *testing.T, code string) roleClient {
	t.Helper()
	c := newClient(t)
	c.exec(`INSERT INTO user_roles (user_id, role_id)
		SELECT u.id, r.id FROM users u, roles r WHERE u.email = $1 AND r.code = $2`, c.email, code)

	return roleClient{c, c.tokens(c.login(c.email, password)).AccessToken}
}

func (c *client) exec(sql string, args ...any) {
	c.t.Helper()
	if _, err := c.pool.Exec(c.t.Context(), sql, args...); err != nil {
		c.t.Fatal(err)
	}
}

func (c roleClient) roles(method, id, body string) *httptest.ResponseRecorder {
	path := "/v1/admin/roles"
	if id != "" {
		path += "/" + id
	}

	return c.send(method, path, c.token, body)
}

func (c roleClient) role(w *httptest.ResponseRecorder, status int) openapi.Role {
	c.t.Helper()
	c.expect(w, status, "")

	var res openapi.RoleResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c roleClient) list() []openapi.Role {
	c.t.Helper()
	w := c.roles("GET", "", "")
	c.expect(w, 200, "")

	var res openapi.RolesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

// find returns the role with a code, or an empty one.
func (c roleClient) find(code string) openapi.Role {
	c.t.Helper()
	for _, r := range c.list() {
		if r.Code == code {
			return r
		}
	}

	return openapi.Role{}
}

func (c roleClient) add(permissions string) openapi.Role {
	c.t.Helper()
	body := `{"code":"` + newRoleCode() + `","name":" Helper ","scope":"platform","permissions":[` + permissions + `]}`
	return c.role(c.roles("POST", "", body), 201)
}

func newRoleCode() string { return "r" + strings.ReplaceAll(uuid.NewString(), "-", "") }

// TestPermissionsAreRequired covers every route that needs a permission, so new
// ones get a negative test by themselves (NFR-SEC-3). The user has no role at all.
func TestPermissionsAreRequired(t *testing.T) {
	c := newClient(t)
	c.exec(`DELETE FROM user_roles WHERE user_id = (SELECT id FROM users WHERE email = $1)`, c.email) // customer
	token := c.tokens(c.login(c.email, password)).AccessToken
	for route := range routePermissions {
		method, path, _ := strings.Cut(route, " ")
		path = strings.NewReplacer(
			":id", uuid.NewString(),
			":assignmentId", uuid.NewString(),
			":storeId", uuid.NewString(),
		).Replace(path)
		if strings.HasSuffix(path, "/summary") {
			path += "?from=2026-03-01&to=2026-03-01"
		}

		c.expect(c.sendKeyed(method, path, "", "{}", uuid.NewString()), 401, "UNAUTHORIZED")
		c.expect(c.sendKeyed(method, path, token, "{}", uuid.NewString()), 403, "FORBIDDEN")
	}
}

func TestStoreRoleDoesNotReachThePlatform(t *testing.T) {
	c := newClient(t)
	code := newRoleCode()
	c.exec(`WITH r AS (INSERT INTO roles (code, name, scope) VALUES ($1, 'Test', 'store') RETURNING id)
		INSERT INTO role_permissions SELECT r.id, p.id FROM r, permissions p WHERE p.code = 'role:manage'`, code)
	c.exec(`WITH s AS (
			INSERT INTO stores (owner_id, name, slug) SELECT id, id::text, id::text FROM users WHERE email = $1
			RETURNING id, owner_id
		)
		INSERT INTO user_roles (user_id, role_id, store_id)
		SELECT s.owner_id, r.id, s.id FROM s, roles r WHERE r.code = $2`,
		c.email, code)

	token := c.tokens(c.login(c.email, password)).AccessToken
	c.expect(c.send("GET", "/v1/admin/roles", token, ""), 403, "FORBIDDEN")
}

func TestRoles(t *testing.T) {
	c := newRoleClient(t, "admin")
	w := c.send("GET", "/v1/admin/permissions", c.token, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"code":"audit:read"`) {
		t.Errorf("permissions: got %d %s", w.Code, w.Body)
	}

	role := c.add(`"category:manage","audit:read","audit:read"`)
	if role.Name != "Helper" || role.IsSystem || role.Scope != "platform" ||
		!slices.Equal(role.Permissions, []string{"audit:read", "category:manage"}) {
		t.Errorf("got %+v", role)
	}

	if got := c.find(role.Code); got.Id != role.Id || !slices.Equal(got.Permissions, role.Permissions) {
		t.Errorf("listed as %+v", got)
	}

	changed := c.role(c.roles("PUT", role.Id, `{"name":"Editor","permissions":[]}`), 200)
	if changed.Name != "Editor" || changed.Code != role.Code ||
		changed.Permissions == nil || len(changed.Permissions) != 0 {
		t.Errorf("got %+v", changed)
	}

	c.expect(c.roles("DELETE", role.Id, ""), 204, "")
	c.expect(c.roles("DELETE", role.Id, ""), 404, "ROLE_NOT_FOUND")
	c.expect(c.roles("PUT", role.Id, `{"name":"Editor","permissions":[]}`), 404, "ROLE_NOT_FOUND")
	c.expect(c.roles("PUT", "nonsense", `{"name":"Editor","permissions":[]}`), 404, "ROLE_NOT_FOUND")

	// Refused and failed requests above must leave no entry.
	var log string
	err := c.pool.QueryRow(t.Context(), `
		SELECT string_agg(a.action || ' ' || coalesce(a.changes->'before'->>'name', '-') || ' ' ||
		                  coalesce(a.changes->'after'->>'name', '-'), ', ' ORDER BY a.id)
		FROM audit_logs a JOIN users u ON u.id = a.actor_id
		WHERE u.email = $1 AND a.entity_type = 'role' AND a.entity_id = $2`, c.email, role.Id).Scan(&log)
	if want := "role.create - Helper, role.update Helper Editor, role.delete Editor -"; err != nil || log != want {
		t.Errorf("audit log %q, %v", log, err)
	}
}

func TestRoleRefusals(t *testing.T) {
	c := newRoleClient(t, "admin")
	w := c.roles("POST", "", `{"code":"Bad Code","name":"","scope":"galaxy","permissions":["nope","nope2"]}`)
	c.expect(w, 422, "VALIDATION_ERROR")
	if n := strings.Count(w.Body.String(), `"field"`); n != 4 {
		t.Errorf("%d fields: %s", n, w.Body)
	}

	c.expect(c.roles("POST", "", `{"code":"admin","name":"Fake","scope":"platform","permissions":[]}`), 409, "CONFLICT")
	c.expect(c.roles("DELETE", c.find("seller").Id, ""), 409, "CONFLICT")

	role := c.add(`"audit:read"`)
	c.expect(c.roles("PUT", role.Id, `{"name":"No permissions"}`), 422, "VALIDATION_ERROR")
	if got := c.find(role.Code); len(got.Permissions) != 1 || got.Name != "Helper" {
		t.Errorf("a refused change was saved: %+v", got)
	}

	c.exec(`INSERT INTO user_roles (user_id, role_id)
		SELECT id, $2::uuid FROM users WHERE email = $1`, c.email, role.Id)
	c.expect(c.roles("DELETE", role.Id, ""), 409, "ROLE_IN_USE")
}

func TestRoleChangeAppliesOnTheNextRequest(t *testing.T) {
	admin := newRoleClient(t, "admin")
	role := admin.add("")
	user := newRoleClient(t, role.Code)
	user.expect(user.roles("GET", "", ""), 403, "FORBIDDEN")

	admin.role(admin.roles("PUT", role.Id, `{"name":"Helper","permissions":["role:manage"]}`), 200)
	user.expect(user.roles("GET", "", ""), 200, "")

	admin.role(admin.roles("PUT", role.Id, `{"name":"Helper","permissions":[]}`), 200)
	user.expect(user.roles("GET", "", ""), 403, "FORBIDDEN")
}

func TestPermissionsWorkWithoutRedis(t *testing.T) {
	c := newRoleClient(t, "admin")
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1/0")
	newAPI(t, &c.engine)
	c.expect(c.roles("GET", "", ""), 200, "")
}

// removeRoleManagers leaves nobody who can manage roles.
func (c *client) removeRoleManagers() {
	c.t.Helper()
	c.exec(`DELETE FROM user_roles WHERE role_id IN (
		SELECT rp.role_id FROM role_permissions rp JOIN permissions p ON p.id = rp.permission_id
		WHERE p.code = 'role:manage')`)
}

func TestLastRoleManagerIsKept(t *testing.T) {
	newClient(t).removeRoleManagers()
	c := newRoleClient(t, "admin")
	admin := c.find("admin")
	c.expect(c.roles("PUT", admin.Id, `{"name":"Admin","permissions":["audit:read"]}`), 409, "CONFLICT")
	if got := c.find("admin"); !slices.Equal(got.Permissions, admin.Permissions) {
		t.Errorf("a refused change was saved: %v", got.Permissions)
	}
}

func TestSeedAdmin(t *testing.T) {
	c := newClient(t)
	c.removeRoleManagers()
	start := func(email, adminPassword string) error {
		t.Setenv("ADMIN_EMAIL", email)
		t.Setenv("ADMIN_PASSWORD", adminPassword)
		app := fx.New(options(), fx.NopLogger)
		err := app.Start(t.Context())
		_ = app.Stop(t.Context())
		return err
	}

	canManageRoles := func(email string) bool {
		token := c.tokens(c.login(email, password)).AccessToken
		return c.send("GET", "/v1/admin/roles", token, "").Code == 200
	}

	if err := start(c.email, "a-different-password"); err == nil || canManageRoles(c.email) {
		t.Errorf("made an admin of an account with another password: %v", err)
	}

	email := "admin-" + c.email
	if err := start(email, password); err != nil {
		t.Fatal(err)
	}

	if !canManageRoles(email) {
		t.Error("the seeded admin cannot manage roles")
	}

	if err := start(c.email, password); err != nil || canManageRoles(c.email) {
		t.Errorf("added an admin although there is one: %v", err)
	}

	c.removeRoleManagers()
	c.newIP() // more logins than the rate limit allows
	if err := start(c.email, password); err != nil {
		t.Fatal(err)
	}

	if !canManageRoles(c.email) {
		t.Error("an existing account with the right password was not made admin")
	}
}
