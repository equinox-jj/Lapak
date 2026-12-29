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

func (c roleClient) review(storeID, action, body string) *httptest.ResponseRecorder {
	return c.send("POST", "/v1/admin/stores/"+storeID+"/"+action, c.token, body)
}

func (c roleClient) reviewed(storeID, action, body, wantStatus string) {
	c.t.Helper()
	w := c.review(storeID, action, body)
	c.expect(w, 200, "")

	var res openapi.StoreResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	if res.Data.Id != storeID || string(res.Data.Status) != wantStatus {
		c.t.Errorf("%s: got %+v, want status %s", action, res.Data, wantStatus)
	}
}

func (c roleClient) stores(query string) openapi.StorePageResponse {
	c.t.Helper()
	w := c.send("GET", "/v1/admin/stores?"+query, c.token, "")
	c.expect(w, 200, "")

	var res openapi.StorePageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res
}

func TestApprovalGivesTheOwnerTheSellerRole(t *testing.T) {
	admin, owner := newRoleClient(t, "admin"), newStoreClient(t)
	s := owner.store(owner.open(newStoreName()), 201)

	// A refusal from the seller check is now cached, and approval must clear it.
	owner.expect(owner.patch(uuid.NewString(), `{"description":"x"}`), 403, "FORBIDDEN")

	admin.reviewed(s.Id, "approve", `{}`, "approved")
	if got := owner.store(owner.patch(s.Id, `{"description":"Shoes"}`), 200); got.Status != "approved" {
		t.Errorf("got %+v", got)
	}

	log := admin.auditLogs("entity=user:" + owner.userID())
	if len(log.Data) != 1 || log.Data[0].Action != "user.assign_role" ||
		(*log.Data[0].Changes.After)["role"] != "seller" || (*log.Data[0].Changes.After)["storeId"] != s.Id {
		t.Errorf("got %+v", log.Data)
	}
}

func TestApprovalKeepsAnExistingSellerRole(t *testing.T) {
	admin, owner := newRoleClient(t, "admin"), newStoreClient(t)
	s := owner.store(owner.open(newStoreName()), 201)
	admin.assigned(admin.assign(owner.userID(), `{"roleId":"`+admin.find("seller").Id+`","storeId":"`+s.Id+`"}`))

	admin.reviewed(s.Id, "approve", `{}`, "approved")
	if log := admin.auditLogs("entity=user:" + owner.userID()); len(log.Data) != 1 {
		t.Errorf("a role that was already there was logged again: %+v", log.Data)
	}
}

func TestStoreReviewTransitions(t *testing.T) {
	admin, owner := newRoleClient(t, "admin"), newStoreClient(t)
	s := owner.store(owner.open(newStoreName()), 201)
	const reason = `{"reason":" Fake goods "}`

	refused := func(actions ...string) {
		t.Helper()
		for _, action := range actions {
			admin.expect(admin.review(s.Id, action, reason), 409, "INVALID_TRANSITION")
		}
	}

	refused("suspend", "reinstate")
	admin.reviewed(s.Id, "reject", reason, "rejected")
	refused("approve", "reject", "suspend", "reinstate")

	owner.store(owner.resubmit(s.Id), 200)
	admin.reviewed(s.Id, "approve", `{}`, "approved")
	refused("approve", "reject", "reinstate")

	admin.reviewed(s.Id, "suspend", reason, "suspended")
	refused("approve", "reject", "suspend")
	admin.reviewed(s.Id, "reinstate", `{}`, "approved")

	log := admin.auditLogs("entity=store:" + s.Id).Data // newest first
	want := []string{"store.reinstate", "store.suspend", "store.approve", "store.reject"}
	if len(log) != len(want) {
		t.Fatalf("got %+v", log)
	}

	for i, action := range want {
		if log[i].Action != action || log[i].Actor.Id != admin.userID() {
			t.Errorf("entry %d: got %+v, want %s", i, log[i], action)
		}
	}

	before, after := *log[1].Changes.Before, *log[1].Changes.After
	if before["status"] != "approved" || after["status"] != "suspended" || after["reason"] != "Fake goods" {
		t.Errorf("suspend: before %v, after %v", before, after)
	}

	if _, ok := (*log[0].Changes.After)["reason"]; ok {
		t.Errorf("an empty reason was logged: %+v", log[0].Changes)
	}
}

func TestOwnerSeesTheReviewReason(t *testing.T) {
	admin, owner := newRoleClient(t, "admin"), newStoreClient(t)
	s := owner.store(owner.open(newStoreName()), 201)
	const reason = `{"reason":" Line 1\nLine 2 "}`

	expect := func(want string) {
		t.Helper()
		got := ""
		if r := owner.mine()[0].StatusReason; r != nil {
			got = *r
		}

		if got != want {
			t.Errorf("got reason %q, want %q", got, want)
		}
	}

	expect("")
	admin.reviewed(s.Id, "reject", reason, "rejected")
	expect("Line 1\nLine 2")
	owner.store(owner.patch(s.Id, `{"description":"Shoes"}`), 200)
	expect("Line 1\nLine 2") // still there while the owner fixes the store
	owner.store(owner.resubmit(s.Id), 200)
	expect("")

	admin.reviewed(s.Id, "approve", `{}`, "approved")
	admin.reviewed(s.Id, "suspend", reason, "suspended")
	expect("Line 1\nLine 2")
	admin.reviewed(s.Id, "reinstate", `{}`, "approved")
	expect("")
}

func TestStoreReviewRefusals(t *testing.T) {
	admin := newRoleClient(t, "admin")
	id := admin.newStore()
	for _, body := range []string{`{}`, `{"reason":" "}`, `{"reason":"` + strings.Repeat("x", 501) + `"}`} {
		admin.expect(admin.review(id, "reject", body), 422, "VALIDATION_ERROR")
		admin.expect(admin.review(id, "suspend", body), 422, "VALIDATION_ERROR")
	}

	admin.expect(admin.review(id, "delete", `{}`), 400, "BAD_REQUEST")
	for _, id := range []string{uuid.NewString(), "nonsense"} {
		admin.expect(admin.review(id, "approve", `{}`), 404, "STORE_NOT_FOUND")
	}

	if log := admin.auditLogs("entity=store:" + id); len(log.Data) != 0 {
		t.Errorf("refused reviews were logged: %+v", log.Data)
	}
}

// Of two admins who decide at once, one wins and the other is told so.
func TestConcurrentStoreReviews(t *testing.T) {
	admin, owner := newRoleClient(t, "admin"), newStoreClient(t)
	s := owner.store(owner.open(newStoreName()), 201)
	actions := []string{"approve", "reject", "approve", "reject"}
	codes := make([]int, len(actions))

	var wg sync.WaitGroup
	for i, action := range actions {
		wg.Go(func() { codes[i] = admin.review(s.Id, action, `{"reason":"x"}`).Code })
	}

	wg.Wait()

	won := 0
	for _, code := range codes {
		switch code {
		case 200:
			won++
		case 409:
		default:
			t.Errorf("status codes %v", codes)
		}
	}

	if log := admin.auditLogs("entity=store:" + s.Id); won != 1 || len(log.Data) != 1 {
		t.Errorf("status codes %v, log %+v", codes, log.Data)
	}
}

func TestListStoresForReview(t *testing.T) {
	admin := newRoleClient(t, "admin")
	first, approved, last := admin.newStore(), admin.newStore(), admin.newStore()
	admin.reviewed(approved, "approve", `{}`, "approved")

	// Oldest first, so these three follow each other at the end of the list.
	page := admin.stores("limit=1&cursor=" + first)
	if len(page.Data) != 1 || page.Data[0].Id != approved || !page.Pagination.HasMore ||
		page.Pagination.NextCursor == nil || *page.Pagination.NextCursor != approved {
		t.Fatalf("got %+v", page)
	}

	page = admin.stores("limit=1&cursor=" + approved)
	if len(page.Data) != 1 || page.Data[0].Id != last || page.Pagination.HasMore || page.Pagination.NextCursor != nil {
		t.Errorf("got %+v", page)
	}

	page = admin.stores("status=pending&cursor=" + first)
	if len(page.Data) != 1 || page.Data[0].Id != last {
		t.Errorf("got %+v", page)
	}

	w := admin.send("GET", "/v1/admin/stores?status=open&cursor=x&limit=0", admin.token, "")
	admin.expect(w, 422, "VALIDATION_ERROR")
	if n := strings.Count(w.Body.String(), `"field"`); n != 3 {
		t.Errorf("%d fields: %s", n, w.Body)
	}
}
