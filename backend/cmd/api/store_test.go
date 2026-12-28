//go:build integration

package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

type storeClient struct {
	*client
	token string
}

// newStoreClient signs in a user with a verified email.
func newStoreClient(t *testing.T) storeClient {
	t.Helper()
	c := newClient(t)
	c.exec(`UPDATE users SET email_verified_at = now() WHERE email = $1`, c.email)

	return storeClient{c, c.tokens(c.login(c.email, password)).AccessToken}
}

func newStoreName() string { return "Toko " + uuid.NewString() }

func (c storeClient) open(name string) *httptest.ResponseRecorder {
	return c.send("POST", "/v1/stores", c.token, `{"name":"`+name+`"}`)
}

func (c storeClient) patch(id, body string) *httptest.ResponseRecorder {
	return c.send("PATCH", "/v1/stores/"+id, c.token, body)
}

func (c storeClient) resubmit(id string) *httptest.ResponseRecorder {
	return c.send("POST", "/v1/stores/"+id+"/resubmit", c.token, "")
}

func (c storeClient) mine() []openapi.Store {
	c.t.Helper()
	w := c.send("GET", "/v1/stores/mine", c.token, "")
	c.expect(w, 200, "")

	var res openapi.StoresResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c storeClient) store(w *httptest.ResponseRecorder, status int) openapi.Store {
	c.t.Helper()
	c.expect(w, status, "")

	var res openapi.StoreResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c storeClient) setStoreStatus(id, status string) {
	c.t.Helper()
	c.exec(`UPDATE stores SET status = $1 WHERE id = $2::uuid`, status, id)
}

func TestOpenStore(t *testing.T) {
	c := newStoreClient(t)
	if stores := c.mine(); len(stores) != 0 {
		t.Errorf("got %+v before opening one", stores)
	}

	name := newStoreName()
	s := c.store(c.send("POST", "/v1/stores", c.token, `{"name":" `+name+` ","description":"Line 1\nLine 2"}`), 201)
	if s.Name != name || s.Slug != strings.ToLower(strings.ReplaceAll(name, " ", "-")) || s.Status != "pending" ||
		*s.Description != "Line 1\nLine 2" || s.LogoUrl != nil {
		t.Errorf("got %+v", s)
	}

	if stores := c.mine(); len(stores) != 1 || stores[0].Id != s.Id {
		t.Errorf("my stores: %+v", stores)
	}

	c.expect(c.open(newStoreName()), 409, "CONFLICT") // one store per user

	other := newStoreClient(t)
	other.expect(other.open(strings.ToUpper(name)), 409, "CONFLICT")
	other.expect(other.open(strings.ReplaceAll(name, " ", "!")), 409, "CONFLICT") // the same link
	other.expect(other.open(""), 422, "VALIDATION_ERROR")
	if other.store(other.open("店"+strings.Repeat("舗", 59)), 201).Slug == "" {
		t.Error("a name without Latin letters has no slug")
	}
}

func TestOpenStoreNeedsAVerifiedEmail(t *testing.T) {
	c := newClient(t)
	token := c.tokens(c.login(c.email, password)).AccessToken
	c.expect(c.send("POST", "/v1/stores", token, `{"name":"`+newStoreName()+`"}`), 403, "EMAIL_NOT_VERIFIED")
	c.expect(c.send("POST", "/v1/stores", "", "{}"), 401, "UNAUTHORIZED")
}

func TestConcurrentStoresOfOneUser(t *testing.T) {
	c := newStoreClient(t)
	codes := make([]int, 6)

	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() { codes[i] = c.open(newStoreName()).Code })
	}

	wg.Wait()

	created := 0
	for _, code := range codes {
		switch code {
		case 201:
			created++
		case 409:
		default:
			t.Errorf("status codes %v", codes)
		}
	}

	if created != 1 || len(c.mine()) != 1 {
		t.Errorf("status codes %v, stores %+v", codes, c.mine())
	}
}

func TestOwnerManagesStoreUntilApproval(t *testing.T) {
	c := newStoreClient(t)
	s := c.store(c.open(newStoreName()), 201)
	c.expect(c.resubmit(s.Id), 409, "INVALID_TRANSITION")

	c.setStoreStatus(s.Id, "rejected")
	renamed := newStoreName()
	changed := c.store(c.patch(s.Id, `{"name":"`+renamed+`","logoUrl":"https://example.com/a.png"}`), 200)
	if changed.Name != renamed || changed.Slug == s.Slug || changed.Status != "rejected" || changed.LogoUrl == nil {
		t.Errorf("got %+v", changed)
	}

	if got := c.store(c.resubmit(s.Id), 200); got.Status != "pending" || got.Name != renamed {
		t.Errorf("got %+v", got)
	}

	// Without the seller role that approval grants, ownership no longer counts.
	c.setStoreStatus(s.Id, "approved")
	c.expect(c.patch(s.Id, `{"name":"x"}`), 403, "FORBIDDEN")
	c.setStoreStatus(s.Id, "suspended")
	c.expect(c.resubmit(s.Id), 403, "FORBIDDEN")
}

func TestSellerManagesApprovedStore(t *testing.T) {
	c, stranger := newStoreClient(t), newStoreClient(t)
	s, other := c.store(c.open(newStoreName()), 201), stranger.store(stranger.open(newStoreName()), 201)
	c.setStoreStatus(s.Id, "approved")
	c.exec(`INSERT INTO user_roles (user_id, role_id, store_id)
		SELECT u.id, r.id, $2::uuid FROM users u, roles r WHERE u.email = $1 AND r.code = 'seller'`, c.email, s.Id)

	renamed := newStoreName()
	changed := c.store(c.patch(s.Id, `{"name":"`+renamed+`","description":"Shoes"}`), 200)
	if changed.Name != renamed || changed.Slug != s.Slug || *changed.Description != "Shoes" {
		t.Errorf("got %+v", changed)
	}

	if got := c.store(c.patch(s.Id, `{"description":""}`), 200); got.Description != nil || got.Name != renamed {
		t.Errorf("got %+v", got)
	}

	c.expect(c.patch(s.Id, `{"name":"`+other.Name+`"}`), 409, "CONFLICT")
	w := c.patch(s.Id, `{"name":"","description":"a\u0000","logoUrl":"javascript:alert(1)"}`)
	c.expect(w, 422, "VALIDATION_ERROR")
	if n := strings.Count(w.Body.String(), `"field"`); n != 3 {
		t.Errorf("%d fields: %s", n, w.Body)
	}

	// A seller of one store cannot reach another, nor learn whether it exists.
	for _, id := range []string{other.Id, uuid.NewString(), "nonsense"} {
		c.expect(c.patch(id, `{"name":"x"}`), 404, "STORE_NOT_FOUND")
		c.expect(c.resubmit(id), 404, "STORE_NOT_FOUND")
	}

	for _, id := range []string{s.Id, uuid.NewString()} {
		stranger.expect(stranger.patch(id, `{"name":"x"}`), 403, "FORBIDDEN")
		stranger.expect(stranger.resubmit(id), 403, "FORBIDDEN")
	}
}

func TestMyStoresIncludeStaffStores(t *testing.T) {
	c := newStoreClient(t)
	id := c.newStore()
	c.exec(`INSERT INTO user_roles (user_id, role_id, store_id)
		SELECT u.id, r.id, $2::uuid FROM users u, roles r WHERE u.email = $1 AND r.code = 'store_staff'`, c.email, id)

	if stores := c.mine(); len(stores) != 1 || stores[0].Id != id {
		t.Errorf("got %+v", stores)
	}
}
