//go:build integration

package main

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

// sellerClient is the seller of an approved store.
type sellerClient struct {
	storeClient
	storeID    string
	categoryID string
}

func newSellerClient(t *testing.T) sellerClient {
	t.Helper()
	c := newStoreClient(t)
	s := c.store(c.open(newStoreName()), 201)
	c.setStoreStatus(s.Id, "approved")
	c.exec(`INSERT INTO user_roles (user_id, role_id, store_id)
		SELECT u.id, r.id, $2::uuid FROM users u, roles r WHERE u.email = $1 AND r.code = 'seller'`, c.email, s.Id)

	return sellerClient{c, s.Id, c.newCategory()}
}

func (c *client) newCategory() string {
	c.t.Helper()
	return c.queryID(`INSERT INTO categories (name, slug) VALUES ($1, $1) RETURNING id`, uuid.NewString())
}

func newSKU() string { return "SKU-" + uuid.NewString() }

func variantJSON(sku string) string {
	return `{"sku":"` + sku + `","attributes":{"size":"42"},` +
		`"price":{"amount":"450000","currency":"IDR"},"weightGrams":800}`
}

// call sends a request to a path below the seller's store.
func (c sellerClient) call(method, path, body string) *httptest.ResponseRecorder {
	return c.send(method, "/v1/stores/"+c.storeID+path, c.token, body)
}

func (c sellerClient) product(w *httptest.ResponseRecorder, status int) openapi.StoreProduct {
	c.t.Helper()
	c.expect(w, status, "")

	var res openapi.StoreProductResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c sellerClient) variant(w *httptest.ResponseRecorder, status int) openapi.StoreVariant {
	c.t.Helper()
	c.expect(w, status, "")

	var res openapi.StoreVariantResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c sellerClient) products(query string) openapi.StoreProductPageResponse {
	c.t.Helper()
	w := c.call("GET", "/products?"+query, "")
	c.expect(w, 200, "")

	var res openapi.StoreProductPageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res
}

// addProduct returns a draft with these variants.
func (c sellerClient) addProduct(name string, variants ...string) openapi.StoreProduct {
	c.t.Helper()
	return c.product(c.call("POST", "/products", `{"name":"`+name+`","categoryId":"`+c.categoryID+
		`","variants":[`+strings.Join(variants, ",")+`]}`), 201)
}

// addImage skips the upload, so there is no such file in storage.
func (c sellerClient) addImage(productID string) {
	c.t.Helper()
	c.exec(`INSERT INTO product_images (product_id, object_key) VALUES ($1::uuid, $2)`, productID, uuid.NewString())
}

func (c sellerClient) setProductStatus(id, status string) *httptest.ResponseRecorder {
	return c.call("PATCH", "/products/"+id, `{"status":"`+status+`"}`)
}

// published returns an active product with one variant.
func (c sellerClient) published() openapi.StoreProduct {
	c.t.Helper()
	p := c.addProduct("Boot", variantJSON(newSKU()))
	c.addImage(p.Id)

	return c.product(c.setProductStatus(p.Id, "active"), 200)
}

func TestCreateProduct(t *testing.T) {
	c := newSellerClient(t)
	name, id := "Rain Sneaker "+uuid.NewString(), uuid.NewString()
	w := c.call("POST", "/products", `{"name":" `+name+` ","categoryId":"`+c.categoryID+
		`","description":"Line 1\nLine 2","variants":[`+variantJSON("B-"+id)+`,`+variantJSON("A-"+id)+`]}`)
	p := c.product(w, 201)
	if p.Name != name || p.Slug != strings.ToLower(strings.ReplaceAll(name, " ", "-")) || p.Status != "draft" ||
		*p.Description != "Line 1\nLine 2" || p.CategoryId != c.categoryID || p.Images == nil {
		t.Errorf("got %+v", p)
	}

	if want := "/v1/stores/" + c.storeID + "/products/" + p.Id; w.Header().Get("Location") != want {
		t.Errorf("location %q", w.Header().Get("Location"))
	}

	if len(p.Variants) != 2 || p.Variants[0].Sku != "A-"+id {
		t.Fatalf("got %+v", p.Variants)
	}

	v := p.Variants[0]
	if v.Attributes["size"] != "42" || v.Price != (openapi.Money{Amount: "450000", Currency: "IDR"}) ||
		v.WeightGrams != 800 || !v.IsActive {
		t.Errorf("got %+v", v)
	}

	// Names may repeat; links may not.
	if again := c.addProduct(name); again.Slug == p.Slug || !strings.HasPrefix(again.Slug, p.Slug) {
		t.Errorf("got %+v", again)
	}

	if c.addProduct("Suggest").Slug == "suggest" {
		t.Error("the slug hides GET /v1/products/suggest")
	}

	if c.addProduct("鞋").Slug == "" {
		t.Error("a name without Latin letters has no slug")
	}
}

func TestProductRefusals(t *testing.T) {
	c := newSellerClient(t)
	p := c.addProduct("Boot", variantJSON(newSKU()))
	taken := p.Variants[0].Sku

	for body, fields := range map[string]int{
		`{}`: 2, // name and categoryId
		`{"name":"x","categoryId":"` + c.categoryID + `","variants":[{},` + variantJSON("a\\nb") + `]}`: 4,
		`{"name":"x","categoryId":"` + c.categoryID + `","variants":[` +
			strings.Repeat(variantJSON("x")+",", 100) + variantJSON("x") + `]}`: 1,
	} {
		w := c.call("POST", "/products", body)
		c.expect(w, 422, "VALIDATION_ERROR")
		if n := strings.Count(w.Body.String(), `"field"`); n != fields {
			t.Errorf("%d fields, want %d: %s", n, fields, w.Body)
		}
	}

	for _, id := range []string{uuid.NewString(), "nonsense"} {
		c.expect(c.call("POST", "/products", `{"name":"x","categoryId":"`+id+`"}`), 404, "CATEGORY_NOT_FOUND")
		c.expect(c.call("PATCH", "/products/"+p.Id, `{"categoryId":"`+id+`"}`), 404, "CATEGORY_NOT_FOUND")
		c.expect(c.call("PATCH", "/products/"+id, `{"name":"x"}`), 404, "PRODUCT_NOT_FOUND")
		c.expect(c.call("POST", "/products/"+id+"/variants", variantJSON(newSKU())), 404, "PRODUCT_NOT_FOUND")
		c.expect(c.call("PATCH", "/variants/"+id, `{"isActive":true}`), 404, "VARIANT_NOT_FOUND")
	}

	// A SKU that is taken adds no product either.
	c.expect(c.call("POST", "/products", `{"name":"x","categoryId":"`+c.categoryID+
		`","variants":[`+variantJSON(newSKU())+`,`+variantJSON(taken)+`]}`), 409, "CONFLICT")
	c.expect(c.call("POST", "/products/"+p.Id+"/variants", variantJSON(taken)), 409, "CONFLICT")
	if n := len(c.products("").Data); n != 1 {
		t.Errorf("%d products", n)
	}

	for _, price := range []string{
		`{"amount":"-1","currency":"IDR"}`,
		`{"amount":"1.5","currency":"IDR"}`,
		`{"amount":"","currency":"IDR"}`,
		`{"amount":"1000000000001","currency":"IDR"}`,
		`{"amount":"99999999999999999999","currency":"IDR"}`,
		`{"amount":"1","currency":"USD"}`,
	} {
		c.expect(c.call("PATCH", "/variants/"+p.Variants[0].Id, `{"price":`+price+`}`), 422, "VALIDATION_ERROR")
	}

	for _, attributes := range []string{`{"":"x"}`, `{"size":""}`, `{"size":"1"," size":"2"}`} {
		body := strings.Replace(variantJSON(newSKU()), `{"size":"42"}`, attributes, 1)
		c.expect(c.call("POST", "/products/"+p.Id+"/variants", body), 422, "VALIDATION_ERROR")
	}

	c.expect(c.setProductStatus(p.Id, "blocked"), 422, "VALIDATION_ERROR")
	c.expect(c.call("PATCH", "/products/"+p.Id, `{"name":" "}`), 422, "VALIDATION_ERROR")
}

func TestUpdateProduct(t *testing.T) {
	c := newSellerClient(t)
	p := c.addProduct("Boot", variantJSON(newSKU()))
	c.addImage(p.Id)

	categoryID := c.newCategory()
	changed := c.product(c.call("PATCH", "/products/"+p.Id,
		`{"name":"Shoe","description":"Warm","categoryId":"`+categoryID+`"}`), 200)
	if changed.Name != "Shoe" || *changed.Description != "Warm" || changed.CategoryId != categoryID ||
		changed.Slug != p.Slug || changed.Status != "draft" || !changed.UpdatedAt.After(p.UpdatedAt) ||
		len(changed.Variants) != 1 || len(changed.Images) != 1 {
		t.Errorf("got %+v", changed)
	}

	got := c.product(c.call("PATCH", "/products/"+p.Id, `{"description":""}`), 200)
	if got.Description != nil || got.Name != "Shoe" {
		t.Errorf("got %+v", got)
	}
}

func TestPublishProduct(t *testing.T) {
	c := newSellerClient(t)
	p := c.addProduct("Boot")
	w := c.setProductStatus(p.Id, "active")
	c.expect(w, 422, "VALIDATION_ERROR")
	if body := w.Body.String(); !strings.Contains(body, `"variants"`) || !strings.Contains(body, `"images"`) {
		t.Errorf("got %s", body)
	}

	v := c.variant(c.call("POST", "/products/"+p.Id+"/variants", variantJSON(newSKU())), 201)
	c.expect(c.setProductStatus(p.Id, "active"), 422, "VALIDATION_ERROR") // no image
	c.addImage(p.Id)
	c.variant(c.call("PATCH", "/variants/"+v.Id, `{"isActive":false}`), 200)
	c.expect(c.setProductStatus(p.Id, "active"), 422, "VALIDATION_ERROR") // no active variant
	c.variant(c.call("PATCH", "/variants/"+v.Id, `{"isActive":true}`), 200)

	for _, status := range []string{"pending", "rejected", "suspended"} {
		c.setStoreStatus(c.storeID, status)
		c.expect(c.setProductStatus(p.Id, "active"), 403, "STORE_NOT_APPROVED")
	}

	c.setStoreStatus(c.storeID, "approved")
	for _, status := range []string{"active", "draft", "active", "archived", "active"} {
		if got := c.product(c.setProductStatus(p.Id, status), 200); string(got.Status) != status {
			t.Errorf("got %s, want %s", got.Status, status)
		}
	}
}

func TestSellerCannotUnblockAProduct(t *testing.T) {
	c := newSellerClient(t)
	p := c.published()
	c.exec(`UPDATE products SET status = 'blocked' WHERE id = $1::uuid`, p.Id)

	for _, status := range []string{"draft", "active", "archived"} {
		c.expect(c.setProductStatus(p.Id, status), 409, "INVALID_TRANSITION")
	}

	// Other changes stay possible, to fix what was wrong.
	if got := c.product(c.call("PATCH", "/products/"+p.Id, `{"name":"Fixed"}`), 200); got.Status != "blocked" {
		t.Errorf("got %+v", got)
	}
}

func TestVariants(t *testing.T) {
	c := newSellerClient(t)
	p := c.published()
	first := p.Variants[0]
	c.expect(c.call("PATCH", "/variants/"+first.Id, `{"isActive":false}`), 409, "CONFLICT")

	second := c.variant(c.call("POST", "/products/"+p.Id+"/variants", variantJSON(newSKU())), 201)
	got := c.variant(c.call("PATCH", "/variants/"+first.Id,
		`{"price":{"amount":"0","currency":"IDR"},"isActive":false}`), 200)
	if got.Price.Amount != "0" || got.IsActive || got.Sku != first.Sku {
		t.Errorf("got %+v", got)
	}

	c.expect(c.call("PATCH", "/variants/"+second.Id, `{"isActive":false}`), 409, "CONFLICT")

	c.exec(`WITH added AS (
			INSERT INTO product_variants (product_id, sku, price)
			SELECT $1::uuid, gen_random_uuid()::text, 1 FROM generate_series(1, 98) RETURNING id
		) INSERT INTO inventory (variant_id) SELECT id FROM added`, p.Id)
	c.expect(c.call("POST", "/products/"+p.Id+"/variants", variantJSON(newSKU())), 409, "CONFLICT")
}

// Deactivating two variants at once must leave one.
func TestConcurrentDeactivationKeepsOneVariant(t *testing.T) {
	c := newSellerClient(t)
	for range 5 {
		p := c.published()
		ids := []string{
			p.Variants[0].Id,
			c.variant(c.call("POST", "/products/"+p.Id+"/variants", variantJSON(newSKU())), 201).Id,
		}
		codes := make([]int, len(ids))

		var wg sync.WaitGroup
		for i, id := range ids {
			wg.Go(func() { codes[i] = c.call("PATCH", "/variants/"+id, `{"isActive":false}`).Code })
		}

		wg.Wait()

		if codes[0]+codes[1] != 200+409 {
			t.Fatalf("status codes %v", codes)
		}
	}
}

func TestProductsOfAnotherStore(t *testing.T) {
	c, other := newSellerClient(t), newSellerClient(t)
	p := other.published()

	c.expect(c.call("PATCH", "/products/"+p.Id, `{"name":"x"}`), 404, "PRODUCT_NOT_FOUND")
	c.expect(c.call("POST", "/products/"+p.Id+"/variants", variantJSON(newSKU())), 404, "PRODUCT_NOT_FOUND")
	c.expect(c.call("PATCH", "/variants/"+p.Variants[0].Id, `{"isActive":false}`), 404, "VARIANT_NOT_FOUND")
	if got := c.products(""); len(got.Data) != 0 {
		t.Errorf("got %+v", got)
	}

	stranger := newStoreClient(t)
	for _, r := range []struct{ method, path string }{
		{"GET", "/products"},
		{"POST", "/products"},
		{"PATCH", "/products/" + p.Id},
		{"POST", "/products/" + p.Id + "/variants"},
		{"PATCH", "/variants/" + p.Variants[0].Id},
		{"PUT", "/products/" + p.Id + "/images"},
		{"POST", "/uploads"},
	} {
		path := "/v1/stores/" + other.storeID + r.path
		c.expect(c.send(r.method, path, c.token, "{}"), 404, "STORE_NOT_FOUND")
		c.expect(c.send(r.method, path, stranger.token, "{}"), 403, "FORBIDDEN")
		c.expect(c.send(r.method, path, "", "{}"), 401, "UNAUTHORIZED")
	}
}

func TestListStoreProducts(t *testing.T) {
	c := newSellerClient(t)
	if got := c.products(""); got.Data == nil || got.Pagination.HasMore {
		t.Errorf("got %+v", got)
	}

	for i := range 3 {
		c.addProduct("Boot "+strconv.Itoa(i), variantJSON(newSKU()))
	}

	active := c.published()
	first := c.products("limit=3")
	if len(first.Data) != 3 || first.Data[0].Id != active.Id || first.Data[1].Name != "Boot 2" ||
		len(first.Data[1].Variants) != 1 || len(first.Data[0].Images) != 1 || !first.Pagination.HasMore {
		t.Fatalf("got %+v", first)
	}

	last := c.products("limit=3&cursor=" + *first.Pagination.NextCursor)
	if len(last.Data) != 1 || last.Data[0].Name != "Boot 0" || last.Pagination.HasMore ||
		last.Pagination.NextCursor != nil {
		t.Errorf("got %+v", last)
	}

	if got := c.products("status=active").Data; len(got) != 1 || got[0].Id != active.Id {
		t.Errorf("got %+v", got)
	}

	c.expect(c.call("GET", "/products?status=x&limit=0&cursor=x", ""), 422, "VALIDATION_ERROR")
}
