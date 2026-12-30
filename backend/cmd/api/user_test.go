//go:build integration

package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

func (c roleClient) setUser(id, status string) *httptest.ResponseRecorder {
	return c.send("PATCH", "/v1/admin/users/"+id, c.token, `{"status":"`+status+`"}`)
}

func (c roleClient) changedUser(w *httptest.ResponseRecorder) openapi.AdminUser {
	c.t.Helper()
	c.expect(w, 200, "")

	var res openapi.AdminUserResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c roleClient) users(query string) openapi.AdminUserPageResponse {
	c.t.Helper()
	w := c.send("GET", "/v1/admin/users?"+query, c.token, "")
	c.expect(w, 200, "")

	var res openapi.AdminUserPageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res
}

// activeSessions counts the sessions and agent tokens that were not revoked.
func (c *client) activeSessions() string {
	c.t.Helper()
	return c.queryText(`SELECT (
		(SELECT count(*) FROM sessions WHERE user_id = u.id AND revoked_at IS NULL) +
		(SELECT count(*) FROM agent_tokens WHERE user_id = u.id AND revoked_at IS NULL)
	)::text FROM users u WHERE email = $1`, c.email)
}

func TestSuspendUser(t *testing.T) {
	admin, user, other := newRoleClient(t, "admin"), newClient(t), newClient(t)
	id := user.userID()
	phone, laptop := user.tokens(user.login(user.email, password)), user.tokens(user.login(user.email, password))
	other.tokens(other.login(other.email, password))
	user.exec(`INSERT INTO agent_tokens (user_id, name, token_hash, expires_at)
		VALUES ($1::uuid, 'Assistant', $2, now() + interval '1 day')`, id, uuid.NewString())

	got := admin.changedUser(admin.setUser(id, "suspended"))
	if got.Id != id || got.Email != user.email || got.FullName != "Budi" || got.EmailVerified ||
		got.Status != "suspended" || time.Since(got.CreatedAt).Abs() > time.Hour {
		t.Errorf("got %+v", got)
	}

	for _, tokens := range []openapi.Tokens{phone, laptop} {
		user.expect(user.send("GET", "/v1/me", tokens.AccessToken, ""), 403, "ACCOUNT_SUSPENDED")
		user.expect(user.refresh(tokens.RefreshToken), 403, "ACCOUNT_SUSPENDED")
	}

	user.expect(user.login(user.email, password), 403, "ACCOUNT_SUSPENDED")
	if user.activeSessions() != "0" || other.activeSessions() != "1" {
		t.Errorf("active: %s of the user and %s of another", user.activeSessions(), other.activeSessions())
	}

	admin.changedUser(admin.setUser(id, "suspended")) // again changes nothing
	if got := admin.changedUser(admin.setUser(id, "active")); got.Status != "active" {
		t.Errorf("got %+v", got)
	}

	// The old sessions stay ended.
	user.expect(user.send("GET", "/v1/me", phone.AccessToken, ""), 401, "UNAUTHORIZED")
	user.expect(user.refresh(phone.RefreshToken), 401, "UNAUTHORIZED")
	token := user.tokens(user.login(user.email, password)).AccessToken
	user.expect(user.send("GET", "/v1/me", token, ""), 200, "")

	log := admin.auditLogs("entity=user:" + id).Data
	if len(log) != 2 || log[0].Action != "user.reinstate" || log[1].Action != "user.suspend" ||
		log[1].Actor.Id != admin.userID() || (*log[1].Changes.Before)["status"] != "active" ||
		(*log[1].Changes.After)["status"] != "suspended" {
		t.Errorf("got %+v", log)
	}
}

func TestSuspendUserRefusals(t *testing.T) {
	admin, user := newRoleClient(t, "admin"), newClient(t)
	id := user.userID()
	for _, status := range []string{"", "deleted", "ACTIVE"} {
		admin.expect(admin.setUser(id, status), 422, "VALIDATION_ERROR")
	}

	admin.expect(admin.setUser(admin.userID(), "suspended"), 409, "CONFLICT")
	for _, unknown := range []string{uuid.NewString(), "nonsense"} {
		admin.expect(admin.setUser(unknown, "suspended"), 404, "USER_NOT_FOUND")
	}

	user.setStatus("deleted")
	admin.expect(admin.setUser(id, "active"), 404, "USER_NOT_FOUND")

	seller := newSellerClient(t)
	seller.expect(seller.send("GET", "/v1/admin/users", seller.token, ""), 403, "FORBIDDEN")
	seller.expect(seller.send("PATCH", "/v1/admin/users/"+admin.userID(), seller.token, `{"status":"suspended"}`),
		403, "FORBIDDEN")
}

func TestLastRoleManagerCannotBeSuspended(t *testing.T) {
	newClient(t).removeRoleManagers()
	admin := newRoleClient(t, "admin")
	helper := newRoleClient(t, admin.add(`"user:manage"`).Code)
	helper.expect(helper.setUser(admin.userID(), "suspended"), 409, "CONFLICT")
	if admin.activeSessions() != "1" {
		t.Error("a refused suspension ended the session")
	}

	// Two admins who suspend each other at once: one of them must stay.
	for range 10 {
		second := newRoleClient(t, "admin")
		first := newRoleClient(t, "admin")
		admin.exec(`UPDATE users SET status = 'suspended' WHERE id = $1::uuid`, admin.userID())

		var wg sync.WaitGroup
		wg.Go(func() { first.setUser(second.userID(), "suspended") })
		wg.Go(func() { second.setUser(first.userID(), "suspended") })
		wg.Wait()

		active := first.queryText(`SELECT count(*)::text FROM users WHERE email IN ($1, $2) AND status = 'active'`,
			first.email, second.email)
		if active != "1" {
			t.Fatalf("%s of 2 admins are active, want 1", active)
		}

		admin.exec(`UPDATE users SET status = 'suspended' WHERE email IN ($1, $2)`, first.email, second.email)
		admin.exec(`UPDATE users SET status = 'active' WHERE id = $1::uuid`, admin.userID())
	}
}

// TestLoginDuringSuspension suspends after login checked the status, but before
// it adds the session. That session would work again after a reinstatement.
func TestLoginDuringSuspension(t *testing.T) {
	c := newClient(t)
	tx, err := c.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()

	if _, err := tx.Exec(t.Context(), `UPDATE users SET status = 'suspended' WHERE email = $1`, c.email); err != nil {
		t.Fatal(err)
	}

	login := make(chan *httptest.ResponseRecorder, 1)
	go func() { login <- c.login(c.email, password) }()

	const waiting = `SELECT count(*)::text FROM pg_stat_activity
		WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%InsertPasswordSession%'`
	for deadline := time.Now().Add(10 * time.Second); c.queryText(waiting) == "0"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("login did not wait for the suspension")
		}
	}

	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	c.expect(<-login, 401, "INVALID_CREDENTIALS")
	if c.activeSessions() != "0" {
		t.Error("the login left a session")
	}
}

func TestListUsers(t *testing.T) {
	admin := newRoleClient(t, "admin")
	name := "Siti 100%_" + uuid.NewString()[:8]
	want := make([]string, 3)
	for i := range want {
		c := newClient(t)
		c.exec(`UPDATE users SET full_name = $1, created_at = '2026-01-01' WHERE email = $2`, name, c.email)
		want[i] = c.userID()
	}

	deleted := newClient(t)
	deleted.exec(`UPDATE users SET full_name = $1, status = 'deleted' WHERE email = $2`, name, deleted.email)

	var got []string
	query := "limit=2&q=" + url.QueryEscape(" "+strings.ToUpper(name)+" ")
	first := admin.users(query)
	if len(first.Data) != 2 || !first.Pagination.HasMore {
		t.Fatalf("got %+v", first)
	}

	second := admin.users(query + "&cursor=" + *first.Pagination.NextCursor)
	if len(second.Data) != 1 || second.Pagination.HasMore {
		t.Fatalf("got %+v", second)
	}

	for _, u := range append(first.Data, second.Data...) {
		got = append(got, u.Id)
	}

	for _, id := range want {
		if n := strings.Count(strings.Join(got, " "), id); n != 1 {
			t.Errorf("listed %s %d times", id, n)
		}
	}

	email := admin.users("q=" + url.QueryEscape(strings.ToUpper(admin.email[:20])))
	if len(email.Data) != 1 || email.Data[0].Id != admin.userID() || email.Data[0].Status != "active" {
		t.Errorf("by email: got %+v", email.Data)
	}

	if newest := admin.users(""); newest.Data[0].Id == want[0] || newest.Pagination.Limit != 20 {
		t.Errorf("got %+v", newest)
	}

	if none := admin.users("q=%25" + uuid.NewString()); len(none.Data) != 0 || none.Pagination.HasMore {
		t.Errorf("got %+v", none)
	}

	for _, bad := range []string{"cursor=x", "limit=0", "q=%00", "q=%ff", "q=" + strings.Repeat("a", 101)} {
		admin.expect(admin.send("GET", "/v1/admin/users?"+bad, admin.token, ""), 422, "VALIDATION_ERROR")
	}
}
