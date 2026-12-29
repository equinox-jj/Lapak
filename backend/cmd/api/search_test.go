//go:build integration

package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

// newWord is in no other test's products.
func newWord() string { return "w" + strings.ReplaceAll(uuid.NewString(), "-", "") }

// publish returns a visible product with one variant at this price.
func (c sellerClient) publish(name string, price int) openapi.StoreProduct {
	c.t.Helper()
	p := c.addProduct(name, strings.Replace(variantJSON(newSKU()), "450000", fmt.Sprint(price), 1))
	c.addImage(p.Id)

	return c.product(c.setProductStatus(p.Id, "active"), 200)
}

func (c sellerClient) stock(variantID string, onHand, reserved int) {
	c.t.Helper()
	c.exec(`INSERT INTO inventory (variant_id, on_hand, reserved) VALUES ($1::uuid, $2, $3)
		ON CONFLICT (variant_id) DO UPDATE SET on_hand = $2, reserved = $3`, variantID, onHand, reserved)
}

// search returns one page as a guest.
func (c *client) search(query string) openapi.ProductPageResponse {
	c.t.Helper()
	w := c.send("GET", "/v1/products?"+query, "", "")
	c.expect(w, 200, "")

	var res openapi.ProductPageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	if res.Data == nil {
		c.t.Error("the list is null")
	}

	return res
}

func names(products []openapi.ProductSummary) string {
	list := make([]string, len(products))
	for i, p := range products {
		list[i], _, _ = strings.Cut(p.Name, " ")
	}

	return strings.Join(list, " ")
}

func (c *client) suggest(q string) []string {
	c.t.Helper()
	w := c.send("GET", "/v1/products/suggest?q="+url.QueryEscape(q), "", "")
	c.expect(w, 200, "")

	var res openapi.SuggestionsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func TestSearchFiltersAndSorts(t *testing.T) {
	c, word := newSellerClient(t), newWord()
	c.publish("A "+word, 300)
	c.publish("B "+word, 100)
	c.publish("C "+word, 200)
	c.publish("D "+word, 200)
	d := c.addProduct("Draft " + word)
	c.addImage(d.Id)

	for query, want := range map[string]string{
		"":                              "D C B A",
		"&sort=newest":                  "D C B A",
		"&sort=price_desc":              "A",
		"&minPrice=200":                 "D C A",
		"&maxPrice=200":                 "D C B",
		"&minPrice=101&maxPrice=299":    "D C",
		"&minPrice=301":                 "",
		"&category=nothing-here":        "",
		"&category=%00":                 "",
		"+nothing":                      "",
		"+-A":                           "D C B",
		"&sort=price_asc&maxPrice=100":  "B",
		"&sort=price_desc&minPrice=300": "A",
		"&sort=price_asc&limit=1":       "B",
	} {
		got := names(c.search("q=" + word + query).Data)
		if query == "&sort=price_desc" {
			got = got[:1] // C and D cost the same, so their order is not fixed
		}

		if got != want {
			t.Errorf("%q: got %q, want %q", query, got, want)
		}
	}

	if got := names(c.search("q=" + strings.ToUpper(word)).Data); got != "D C B A" {
		t.Errorf("in capitals: got %q", got)
	}

	for _, query := range []string{
		"q=" + strings.Repeat("x", 101), "q=%00", "q=%ff", "minPrice=-1", "maxPrice=-1", "sort=x",
		"limit=0", "limit=101", "cursor=x",
	} {
		c.expect(c.send("GET", "/v1/products?"+query, "", ""), 422, "VALIDATION_ERROR")
	}

	c.expect(c.send("GET", "/v1/products?minPrice=x", "", ""), 400, "BAD_REQUEST")
	c.search("q=" + url.QueryEscape(`"' & | ! ( :* <-> \`)) // no syntax can fail
}

func TestSearchPages(t *testing.T) {
	c, word := newSellerClient(t), newWord()
	for i := range 5 {
		c.publish(fmt.Sprintf("%d %s", i, word), 100+i/2) // some cost the same
	}

	for _, sort := range []string{"newest", "price_asc", "price_desc"} {
		var got []string
		cursor := ""
		for page := range 3 {
			res := c.search("q=" + word + "&limit=2&sort=" + sort + cursor)
			for _, p := range res.Data {
				got = append(got, p.Price.Amount+p.Id)
			}

			if res.Pagination.HasMore != (page < 2) {
				t.Fatalf("%s, page %d: %+v", sort, page, res.Pagination)
			}

			if res.Pagination.HasMore {
				cursor = "&cursor=" + *res.Pagination.NextCursor
			}
		}

		if unique := slices.Compact(slices.Sorted(slices.Values(got))); len(got) != 5 || len(unique) != 5 {
			t.Errorf("%s: got %v", sort, got)
		}

		descending := slices.Clone(got)
		slices.Reverse(descending)
		if (sort == "price_asc" && !slices.IsSorted(got)) || (sort == "price_desc" && !slices.IsSorted(descending)) {
			t.Errorf("%s: got %v", sort, got)
		}
	}
}

func TestSearchByCategoryIncludesSubcategories(t *testing.T) {
	c := newSellerClient(t)
	child := c.queryID(`INSERT INTO categories (parent_id, name, slug) VALUES ($1::uuid, $2, $2) RETURNING id`,
		c.categoryID, uuid.NewString())
	slug := func(id string) (slug string) {
		row := c.pool.QueryRow(t.Context(), `SELECT slug FROM categories WHERE id = $1::uuid`, id)
		if err := row.Scan(&slug); err != nil {
			t.Fatal(err)
		}

		return slug
	}

	c.publish("Parent", 1)
	parentID := c.categoryID
	c.categoryID = child
	c.publish("Child", 1)

	if got := names(c.search("category=" + slug(parentID)).Data); got != "Child Parent" {
		t.Errorf("got %q", got)
	}

	if got := names(c.search("category=" + slug(child)).Data); got != "Child" {
		t.Errorf("got %q", got)
	}
}

func TestOnlyVisibleProductsArePublic(t *testing.T) {
	c, word := newSellerClient(t), newWord()
	other := c.publish("Other "+word, 1)
	p := c.publish("Boot "+word, 1)
	path := "/v1/products/" + p.Slug

	visible := func(want bool) {
		t.Helper()
		status, count := 200, 1
		if !want {
			status, count = 404, 0
		}

		c.expect(c.send("GET", path, "", ""), status, "")
		c.expect(c.send("GET", path+"/similar", "", ""), status, "")
		if n := len(c.search("q=boot+" + word).Data); n != count {
			t.Errorf("search found %d, want %d", n, count)
		}

		if n := len(c.suggest("boot " + word)); n != count {
			t.Errorf("%d suggestions, want %d", n, count)
		}

		w := c.send("GET", "/v1/products/"+other.Slug+"/similar", "", "")
		if w.Code == 200 && strings.Contains(w.Body.String(), p.Id) != want {
			t.Errorf("similar: %s", w.Body)
		}
	}

	visible(true)
	for _, status := range []string{"draft", "archived", "blocked"} {
		c.exec(`UPDATE products SET status = $1 WHERE id = $2::uuid`, status, p.Id)
		visible(false)
	}

	c.exec(`UPDATE products SET status = 'active' WHERE id = $1::uuid`, p.Id)
	c.setStoreStatus(c.storeID, "suspended")
	visible(false)
	c.setStoreStatus(c.storeID, "approved")
	visible(true)

	for _, slug := range []string{"nothing-here", "%00", "%ff"} {
		c.expect(c.send("GET", "/v1/products/"+slug, "", ""), 404, "PRODUCT_NOT_FOUND")
		c.expect(c.send("GET", "/v1/products/"+slug+"/similar", "", ""), 404, "PRODUCT_NOT_FOUND")
	}
}

func TestProductPage(t *testing.T) {
	c, word := newSellerClient(t), newWord()
	p := c.publish("Boot "+word, 500)
	first := p.Variants[0].Id
	cheap := strings.Replace(variantJSON(newSKU()), "450000", "300", 1)
	second := c.variant(c.call("POST", "/products/"+p.Id+"/variants", cheap), 201).Id

	// The lowest price counts, and follows every change.
	listed := func(price string, soldOut bool) {
		t.Helper()
		got := c.search("q=" + word).Data
		if len(got) != 1 || got[0].Price != (openapi.Money{Amount: price, Currency: "IDR"}) ||
			got[0].SoldOut != soldOut || got[0].Store.Id != c.storeID ||
			!strings.HasSuffix(got[0].ImageUrl, p.Images[0].Key) {
			t.Errorf("got %+v", got)
		}
	}

	listed("300", true)
	c.stock(first, 5, 2)
	listed("300", false)
	c.stock(first, 2, 2)
	listed("300", true)
	c.variant(c.call("PATCH", "/variants/"+second, `{"price":{"amount":"900","currency":"IDR"}}`), 200)
	listed("500", true)
	c.variant(c.call("PATCH", "/variants/"+first, `{"isActive":false}`), 200)
	c.stock(first, 9, 0) // stock of an inactive variant does not count
	listed("900", true)

	c.stock(second, 9, 2)
	w := c.send("GET", "/v1/products/"+p.Slug, "", "")
	c.expect(w, 200, "")

	var res openapi.ProductResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}

	got := res.Data
	if got.Id != p.Id || got.Store.Id != c.storeID || got.CategoryId != c.categoryID || got.Description != nil ||
		len(got.Images) != 1 || len(got.Variants) != 1 {
		t.Fatalf("got %+v", got)
	}

	if v := got.Variants[0]; v.Id != second || v.Available != 7 || v.Price.Amount != "900" ||
		v.Attributes["size"] != "42" {
		t.Errorf("got %+v", v)
	}
}

func TestSimilarProducts(t *testing.T) {
	c := newSellerClient(t)
	p := c.publish("Boot", 1)
	similar := func() []openapi.ProductSummary {
		w := c.send("GET", "/v1/products/"+p.Slug+"/similar", "", "")
		c.expect(w, 200, "")

		var res openapi.ProductSummariesResponse
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}

		return res.Data
	}

	if got := similar(); got == nil || len(got) != 0 {
		t.Errorf("got %+v", got)
	}

	for i := range 9 {
		c.publish(fmt.Sprintf("%d Shoe", i), 1)
	}

	if got := names(similar()); got != "8 7 6 5 4 3 2 1" {
		t.Errorf("got %q", got)
	}
}

func TestSuggestions(t *testing.T) {
	c, word := newSellerClient(t), newWord()
	for i := range 9 {
		c.publish(fmt.Sprintf("Rain %s %d", word, i), 1)
	}

	c.publish("Rain "+word+" 0", 1) // the same name once
	if got := c.suggest(word[:30] + " rai"); len(got) != 8 || got[0] != "Rain "+word+" 0" || got[1] == got[0] {
		t.Errorf("got %v", got)
	}

	for _, q := range []string{"nothing " + word, "&|!", `':* \`} {
		if got := c.suggest(q); got == nil || len(got) != 0 {
			t.Errorf("%q: got %v", q, got)
		}
	}

	for _, q := range []string{"", "q=", "q=a", "q=%ff%ff", "q=" + strings.Repeat("x", 101)} {
		if w := c.send("GET", "/v1/products/suggest?"+q, "", ""); w.Code != 422 && (q != "" || w.Code != 400) {
			t.Errorf("%q: got %d %s", q, w.Code, w.Body)
		}
	}
}
