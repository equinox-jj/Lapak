//go:build integration

package main

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

func (c *client) profile(w *httptest.ResponseRecorder) openapi.Profile {
	c.t.Helper()
	c.expect(w, 200, "")

	var res openapi.ProfileResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c *client) sessions(accessToken string) []openapi.Session {
	c.t.Helper()
	w := c.send("GET", "/v1/me/sessions", accessToken, "")
	c.expect(w, 200, "")

	var res openapi.SessionsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func TestProfile(t *testing.T) {
	c := newClient(t)
	token := c.tokens(c.login(c.email, password)).AccessToken
	patch := func(body string) *httptest.ResponseRecorder { return c.send("PATCH", "/v1/me", token, body) }

	c.expect(c.send("GET", "/v1/me", "", ""), 401, "UNAUTHORIZED")

	me := c.profile(c.send("GET", "/v1/me", token, ""))
	if me.Email != c.email || me.FullName != "Budi" || me.EmailVerified || me.Phone != nil || me.AvatarUrl != nil {
		t.Errorf("got %+v", me)
	}
	if len(me.Roles) != 1 || me.Roles[0].Code != "customer" || me.Roles[0].StoreId != nil ||
		!slices.Equal(me.Roles[0].Permissions, []string{"order:create", "order:read_own", "review:write"}) {
		t.Errorf("roles %+v", me.Roles)
	}

	me = c.profile(patch(`{
		"fullName": " Budi Santoso ", "phone": "+62 812-3456-7890", "avatarUrl": "https://example.com/a.png"
	}`))
	if me.FullName != "Budi Santoso" || *me.Phone != "+6281234567890" || *me.AvatarUrl != "https://example.com/a.png" {
		t.Errorf("got %+v", me)
	}

	me = c.profile(patch(`{"phone":""}`))
	if me.Phone != nil || me.FullName != "Budi Santoso" || me.AvatarUrl == nil {
		t.Errorf("clearing the phone changed something else: %+v", me)
	}

	w := patch(`{"fullName":"","phone":"nope","avatarUrl":"javascript:alert(1)"}`)
	c.expect(w, 422, "VALIDATION_ERROR")
	if strings.Count(w.Body.String(), `"field"`) != 3 {
		t.Errorf("got %s", w.Body)
	}
}

func TestProfileShowsStoreRoles(t *testing.T) {
	c := newClient(t)
	token := c.tokens(c.login(c.email, password)).AccessToken

	var storeID string
	err := c.pool.QueryRow(t.Context(), `
		WITH s AS (
			INSERT INTO stores (owner_id, name, slug) SELECT id, 'Toko Budi', id::text FROM users WHERE email = $1
			RETURNING id, owner_id
		)
		INSERT INTO user_roles (user_id, role_id, store_id)
		SELECT s.owner_id, r.id, s.id FROM s, roles r WHERE r.code = 'seller'
		RETURNING store_id`, c.email).Scan(&storeID)
	if err != nil {
		t.Fatal(err)
	}

	roles := c.profile(c.send("GET", "/v1/me", token, "")).Roles
	if len(roles) != 2 || roles[1].Code != "seller" || roles[1].StoreId == nil || *roles[1].StoreId != storeID ||
		!slices.Contains(roles[1].Permissions, "product:write") {
		t.Errorf("roles %+v", roles)
	}
}

func TestSessions(t *testing.T) {
	c, stranger := newClient(t), newClient(t)
	laptop, phone := c.tokens(c.login(c.email, password)), c.tokens(c.login(c.email, password))
	other := stranger.tokens(stranger.login(stranger.email, password))
	phoneID, _, _ := strings.Cut(phone.RefreshToken, ".")

	revoke := func(accessToken, id string) *httptest.ResponseRecorder {
		return c.send("DELETE", "/v1/me/sessions/"+id, accessToken, "")
	}

	list := c.sessions(laptop.AccessToken)
	if len(list) != 2 || list[0].Id != phoneID || list[0].Current || !list[1].Current ||
		list[0].DeviceName == nil || *list[0].DeviceName != "Pixel 9" || time.Since(list[0].CreatedAt) > time.Minute {
		t.Fatalf("got %+v", list)
	}

	c.expect(revoke(other.AccessToken, phoneID), 404, "SESSION_NOT_FOUND")
	c.expect(revoke(laptop.AccessToken, "nonsense"), 404, "SESSION_NOT_FOUND")
	c.expect(revoke(laptop.AccessToken, phoneID), 204, "")
	c.expect(revoke(laptop.AccessToken, phoneID), 404, "SESSION_NOT_FOUND")
	c.expect(c.refresh(phone.RefreshToken), 401, "UNAUTHORIZED")
	c.expect(c.send("GET", "/v1/me", phone.AccessToken, ""), 401, "UNAUTHORIZED")

	if list := c.sessions(laptop.AccessToken); len(list) != 1 || !list[0].Current {
		t.Errorf("got %+v", list)
	}
}
