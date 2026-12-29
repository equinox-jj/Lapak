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

func (c roleClient) block(productID, reason string) *httptest.ResponseRecorder {
	return c.send("POST", "/v1/admin/products/"+productID+"/block", c.token, `{"reason":"`+reason+`"}`)
}

func (c roleClient) unblock(productID string) *httptest.ResponseRecorder {
	return c.send("POST", "/v1/admin/products/"+productID+"/unblock", c.token, "")
}

func TestBlockProduct(t *testing.T) {
	c, admin := newSellerClient(t), newRoleClient(t, "admin")
	p := c.published()
	page := "/v1/products/" + p.Slug
	c.expect(c.send("GET", page, "", ""), 200, "")

	admin.expect(admin.block(p.Id, ` Fake\nbrand `), 204, "")
	c.expect(c.send("GET", page, "", ""), 404, "PRODUCT_NOT_FOUND")

	got := c.products("status=blocked").Data
	if len(got) != 1 || got[0].Id != p.Id || got[0].BlockReason == nil || *got[0].BlockReason != "Fake\nbrand" {
		t.Errorf("got %+v", got)
	}

	// The seller can fix the product, but not publish it.
	fixed := c.product(c.call("PATCH", "/products/"+p.Id, `{"name":"Fixed"}`), 200)
	if fixed.Status != "blocked" || fixed.BlockReason == nil {
		t.Errorf("got %+v", fixed)
	}

	c.expect(c.setProductStatus(p.Id, "active"), 409, "INVALID_TRANSITION")
	c.variant(c.call("PATCH", "/variants/"+p.Variants[0].Id, `{"isActive":false}`), 200)

	admin.expect(admin.unblock(p.Id), 204, "")
	if got := c.products("").Data[0]; got.Status != "draft" || got.BlockReason != nil {
		t.Errorf("got %+v", got)
	}

	c.expect(c.setProductStatus(p.Id, "active"), 422, "VALIDATION_ERROR") // no active variant now
	c.variant(c.call("PATCH", "/variants/"+p.Variants[0].Id, `{"isActive":true}`), 200)
	c.product(c.setProductStatus(p.Id, "active"), 200)
	c.expect(c.send("GET", page, "", ""), 200, "")

	log := admin.auditLogs("entity=product:" + p.Id).Data
	if len(log) != 2 || log[0].Action != "product.unblock" || log[1].Action != "product.block" {
		t.Fatalf("got %+v", log)
	}

	if before, after := *log[1].Changes.Before, *log[1].Changes.After; before["status"] != "active" ||
		after["status"] != "blocked" || after["reason"] != "Fake\nbrand" {
		t.Errorf("before %v, after %v", before, after)
	}
}

func (c roleClient) allProducts(query string) openapi.AdminProductPageResponse {
	c.t.Helper()
	w := c.send("GET", "/v1/admin/products?"+query, c.token, "")
	c.expect(w, 200, "")

	var res openapi.AdminProductPageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	if res.Data == nil {
		c.t.Error("the list is null")
	}

	return res
}

func TestListAdminProducts(t *testing.T) {
	first, second, admin := newSellerClient(t), newSellerClient(t), newRoleClient(t, "admin")
	word := newWord()
	draft := first.addProduct("Draft " + word)
	active := second.publish("Active "+word, 1)
	blocked := first.publish("Blocked "+word, 1)
	admin.expect(admin.block(blocked.Id, "Fake"), 204, "")
	second.setStoreStatus(second.storeID, "suspended") // still listed

	page := admin.allProducts("limit=2&q=" + word)
	if len(page.Data) != 2 || page.Data[0].Product.Id != blocked.Id || page.Data[1].Product.Id != active.Id ||
		!page.Pagination.HasMore {
		t.Fatalf("got %+v", page)
	}

	if got := page.Data[0]; got.Store.Id != first.storeID || *got.Product.BlockReason != "Fake" ||
		len(got.Product.Variants) != 1 || len(got.Product.Images) != 1 {
		t.Errorf("got %+v", got)
	}

	if got := page.Data[1]; got.Store.Id != second.storeID || got.Product.BlockReason != nil {
		t.Errorf("got %+v", got)
	}

	last := admin.allProducts("limit=2&q=" + word + "&cursor=" + *page.Pagination.NextCursor)
	if len(last.Data) != 1 || last.Data[0].Product.Id != draft.Id || last.Pagination.HasMore {
		t.Errorf("got %+v", last)
	}

	if got := admin.allProducts("status=blocked&q=" + word).Data; len(got) != 1 || got[0].Product.Id != blocked.Id {
		t.Errorf("got %+v", got)
	}

	admin.allProducts("q=nothing-" + word)
	if len(admin.allProducts("").Data) == 0 {
		t.Error("nothing without a filter")
	}

	w := admin.send("GET", "/v1/admin/products?q=%00&status=x&limit=0&cursor=x", admin.token, "")
	admin.expect(w, 422, "VALIDATION_ERROR")
	if n := strings.Count(w.Body.String(), `"field"`); n != 4 {
		t.Errorf("%d fields: %s", n, w.Body)
	}
}

func TestBlockProductRefusals(t *testing.T) {
	c, admin := newSellerClient(t), newRoleClient(t, "admin")
	p := c.addProduct("Boot")

	for _, reason := range []string{"", " ", strings.Repeat("x", 501)} {
		admin.expect(admin.block(p.Id, reason), 422, "VALIDATION_ERROR")
	}

	for _, id := range []string{uuid.NewString(), "nonsense"} {
		admin.expect(admin.block(id, "x"), 404, "PRODUCT_NOT_FOUND")
		admin.expect(admin.unblock(id), 404, "PRODUCT_NOT_FOUND")
	}

	admin.expect(admin.unblock(p.Id), 409, "INVALID_TRANSITION")
	admin.expect(admin.block(p.Id, "x"), 204, "") // a draft can be blocked too
	admin.expect(admin.block(p.Id, "y"), 409, "INVALID_TRANSITION")

	// product:write for the store does not reach moderation.
	seller := roleClient{c.client, c.token}
	seller.expect(seller.unblock(p.Id), 403, "FORBIDDEN")
}

// A seller who publishes while an admin blocks must not undo the block.
func TestPublishingDoesNotUndoABlock(t *testing.T) {
	c, admin := newSellerClient(t), newRoleClient(t, "admin")
	for range 5 {
		p := c.published()
		c.product(c.setProductStatus(p.Id, "draft"), 200)

		var (
			wg      sync.WaitGroup
			blocked int
		)

		wg.Go(func() { blocked = admin.block(p.Id, "x").Code })
		wg.Go(func() { c.setProductStatus(p.Id, "active") })
		wg.Wait()

		if status := c.products("limit=1").Data[0].Status; blocked != 204 || status != "blocked" {
			t.Fatalf("block replied %d, the product is %s", blocked, status)
		}
	}
}
