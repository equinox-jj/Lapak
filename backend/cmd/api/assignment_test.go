//go:build integration

package main

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

func (c *client) queryID(sql string, args ...any) string {
	c.t.Helper()
	var id uuid.UUID
	if err := c.pool.QueryRow(c.t.Context(), sql, args...).Scan(&id); err != nil {
		c.t.Fatal(err)
	}

	return id.String()
}

func (c *client) userID() string {
	c.t.Helper()
	return c.queryID(`SELECT id FROM users WHERE email = $1`, c.email)
}

// newStore returns a store that belongs to somebody else.
func (c *client) newStore() string {
	c.t.Helper()
	return c.queryID(`
		WITH u AS (INSERT INTO users (email, full_name) VALUES ($1, 'Owner') RETURNING id)
		INSERT INTO stores (owner_id, name, slug) SELECT id, id::text, id::text FROM u RETURNING id`,
		uuid.NewString()+"@example.com")
}

func (c roleClient) assign(userID, body string) *httptest.ResponseRecorder {
	return c.send("POST", "/v1/admin/users/"+userID+"/roles", c.token, body)
}

func (c roleClient) remove(userID, assignmentID string) *httptest.ResponseRecorder {
	return c.send("DELETE", "/v1/admin/users/"+userID+"/roles/"+assignmentID, c.token, "")
}

func (c roleClient) assigned(w *httptest.ResponseRecorder) openapi.RoleAssignment {
	c.t.Helper()
	c.expect(w, 201, "")

	var res openapi.RoleAssignmentResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c roleClient) auditLogs(query string) openapi.AuditLogsResponse {
	c.t.Helper()
	w := c.send("GET", "/v1/admin/audit-logs?"+query, c.token, "")
	c.expect(w, 200, "")

	var res openapi.AuditLogsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res
}

func TestListUserRoles(t *testing.T) {
	admin, user := newRoleClient(t, "admin"), newClient(t)
	userID, storeID := user.userID(), user.newStore()
	added := admin.assigned(admin.assign(userID,
		`{"roleId":"`+admin.find("store_staff").Id+`","storeId":"`+storeID+`"}`))

	w := admin.send("GET", "/v1/admin/users/"+userID+"/roles", admin.token, "")
	admin.expect(w, 200, "")

	var res openapi.RoleAssignmentsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}

	if len(res.Data) != 2 || res.Data[0].RoleCode != "customer" || res.Data[0].StoreId != nil {
		t.Fatalf("got %+v", res.Data)
	}

	staff := res.Data[1]
	if staff.Id != added.Id || staff.UserId != userID || staff.RoleId != added.RoleId || *staff.StoreId != storeID ||
		staff.RoleCode != "store_staff" || staff.RoleName != "Store staff" || added.RoleName != staff.RoleName {
		t.Errorf("listed %+v, added %+v", staff, added)
	}

	admin.expect(admin.remove(userID, res.Data[0].Id), 204, "") // an ID from the list works
	for _, id := range []string{uuid.NewString(), "nonsense"} {
		admin.expect(admin.send("GET", "/v1/admin/users/"+id+"/roles", admin.token, ""), 404, "USER_NOT_FOUND")
	}
}

// TestNewRoleWorksWithoutACodeChange is the feature's "Done when".
func TestNewRoleWorksWithoutACodeChange(t *testing.T) {
	admin, user := newRoleClient(t, "admin"), newClient(t)
	token, userID := user.tokens(user.login(user.email, password)).AccessToken, user.userID()
	readLog := func() *httptest.ResponseRecorder { return user.send("GET", "/v1/admin/audit-logs", token, "") }
	user.expect(readLog(), 403, "FORBIDDEN")

	role := admin.add(`"audit:read"`)
	body := `{"roleId":"` + role.Id + `"}`
	a := admin.assigned(admin.assign(userID, body))
	if a.UserId != userID || a.RoleId != role.Id || a.StoreId != nil {
		t.Errorf("got %+v", a)
	}

	user.expect(readLog(), 200, "")
	admin.expect(admin.assign(userID, body), 409, "CONFLICT")
	admin.expect(admin.roles("DELETE", role.Id, ""), 409, "ROLE_IN_USE")

	admin.expect(admin.remove(admin.userID(), a.Id), 404, "ASSIGNMENT_NOT_FOUND") // another user's
	admin.expect(admin.remove(userID, a.Id), 204, "")
	user.expect(readLog(), 403, "FORBIDDEN")
	admin.expect(admin.remove(userID, a.Id), 404, "ASSIGNMENT_NOT_FOUND")

	log := admin.auditLogs("entity=user:" + userID)
	if len(log.Data) != 2 || log.Data[0].Action != "user.remove_role" || log.Data[1].Action != "user.assign_role" {
		t.Fatalf("got %+v", log.Data)
	}

	removed, added := log.Data[0].Changes, log.Data[1].Changes
	if removed.After != nil || (*removed.Before)["role"] != role.Code ||
		added.Before != nil || (*added.After)["role"] != role.Code || log.Data[1].Actor.Id != admin.userID() {
		t.Errorf("got %+v", log.Data)
	}
}

func TestAssignRoleChecksTheStore(t *testing.T) {
	admin, user := newRoleClient(t, "admin"), newClient(t)
	userID, storeA, storeB := user.userID(), user.newStore(), user.newStore()
	platform, store := admin.add("").Id, admin.find("store_staff").Id
	body := func(roleID, storeID string) string {
		return `{"roleId":"` + roleID + `","storeId":"` + storeID + `"}`
	}

	admin.expect(admin.assign(userID, body(platform, storeA)), 422, "VALIDATION_ERROR")
	admin.expect(admin.assign(userID, `{"roleId":"`+store+`"}`), 422, "VALIDATION_ERROR")
	admin.expect(admin.assign(userID, body(store, uuid.NewString())), 404, "STORE_NOT_FOUND")
	admin.expect(admin.assign(userID, body(store, "nonsense")), 404, "STORE_NOT_FOUND")
	admin.expect(admin.assign(userID, body(uuid.NewString(), storeA)), 404, "ROLE_NOT_FOUND")
	admin.expect(admin.assign(uuid.NewString(), body(store, storeA)), 404, "USER_NOT_FOUND")
	admin.expect(admin.assign("nonsense", body(store, storeA)), 404, "USER_NOT_FOUND")
	if log := admin.auditLogs("entity=user:" + userID); len(log.Data) != 0 {
		t.Errorf("refused changes were logged: %+v", log.Data)
	}

	a := admin.assigned(admin.assign(userID, body(store, storeA)))
	if a.StoreId == nil || *a.StoreId != storeA {
		t.Errorf("got %+v", a)
	}

	admin.expect(admin.assign(userID, body(store, storeA)), 409, "CONFLICT")
	admin.assigned(admin.assign(userID, body(store, storeB))) // the same role in another store
}

// Two admins who remove each other must not leave nobody.
func TestConcurrentRemovalKeepsOneRoleManager(t *testing.T) {
	newClient(t).removeRoleManagers()
	admins := []roleClient{newRoleClient(t, "admin"), newRoleClient(t, "admin")}
	assignment := func(c roleClient) string {
		return c.queryID(`SELECT ur.id FROM user_roles ur
			JOIN roles r ON r.id = ur.role_id JOIN users u ON u.id = ur.user_id
			WHERE u.email = $1 AND r.code = 'admin'`, c.email)
	}

	userIDs := []string{admins[0].userID(), admins[1].userID()}
	assignments := []string{assignment(admins[0]), assignment(admins[1])}
	codes := make([]int, 2)

	var wg sync.WaitGroup
	for i, c := range admins {
		wg.Go(func() { codes[i] = c.remove(userIDs[1-i], assignments[1-i]).Code })
	}

	wg.Wait()

	// The loser gets 409, or 403 if it was already no admin when it asked.
	if (codes[0] == 204) == (codes[1] == 204) {
		t.Fatalf("status codes %v", codes)
	}

	last := 0
	if codes[1] == 204 {
		last = 1
	}

	admins[last].expect(admins[last].remove(userIDs[last], assignments[last]), 409, "CONFLICT")
	if log := admins[last].auditLogs("entity=user:" + userIDs[last]); len(log.Data) != 0 {
		t.Errorf("a refused removal was logged: %+v", log.Data)
	}
}

func TestAuditLogPages(t *testing.T) {
	c := newRoleClient(t, "admin")
	var want []string
	for range 5 {
		want = append([]string{c.add("").Id}, want...) // newest first
	}

	var got []string
	query := "limit=2&actor=" + c.userID()
	for next := ""; ; {
		page := c.auditLogs(query + next)
		for _, l := range page.Data {
			got = append(got, l.EntityId)
		}

		if page.Pagination.HasMore != (page.Pagination.NextCursor != nil) || len(got) > len(want) {
			t.Fatalf("got %+v", page)
		}

		if !page.Pagination.HasMore {
			break
		}

		next = "&cursor=" + url.QueryEscape(*page.Pagination.NextCursor)
	}

	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, want %v", got, want)
	}

	if log := c.auditLogs("entity=user&actor=" + c.userID()); len(log.Data) != 0 {
		t.Errorf("the entity filter let through %+v", log.Data)
	}

	w := c.send("GET", "/v1/admin/audit-logs?actor=me&cursor=x&limit=101", c.token, "")
	c.expect(w, 422, "VALIDATION_ERROR")
	if n := strings.Count(w.Body.String(), `"field"`); n != 3 {
		t.Errorf("%d fields: %s", n, w.Body)
	}

	c.expect(c.send("GET", "/v1/admin/audit-logs?limit=many", c.token, ""), 400, "BAD_REQUEST")
}
