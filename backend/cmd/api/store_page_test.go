//go:build integration

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

func TestStorePage(t *testing.T) {
	c, other := newSellerClient(t), newSellerClient(t)
	s := c.store(c.patch(c.storeID, `{"description":"Shoes","logoUrl":"https://example.com/a.png"}`), 200)
	page := "/v1/stores/by-slug/" + s.Slug

	w := c.send("GET", page, "", "")
	c.expect(w, 200, "")

	var res openapi.PublicStoreResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}

	if got := res.Data; got.Id != s.Id || got.Name != s.Name || got.Slug != s.Slug || *got.Description != "Shoes" ||
		*got.LogoUrl != "https://example.com/a.png" || strings.Contains(w.Body.String(), "status") {
		t.Errorf("got %s", w.Body)
	}

	c.publish("A", 200)
	c.publish("B", 100)
	c.addProduct("Draft")
	other.publish("Other", 1)

	for query, want := range map[string]string{
		"":                "B A",
		"&sort=price_asc": "B A",
		"&minPrice=150":   "A",
		"&q=other":        "",
	} {
		if got := names(c.search("store=" + s.Slug + query).Data); got != want {
			t.Errorf("%q: got %q, want %q", query, got, want)
		}
	}

	for _, slug := range []string{"nothing-here", "%00", "%ff"} {
		c.expect(c.send("GET", "/v1/stores/by-slug/"+slug, "", ""), 404, "STORE_NOT_FOUND")
		if got := c.search("store=" + slug).Data; len(got) != 0 {
			t.Errorf("%s: got %+v", slug, got)
		}
	}

	for _, status := range []string{"pending", "rejected", "suspended"} {
		c.setStoreStatus(c.storeID, status)
		c.expect(c.send("GET", page, "", ""), 404, "STORE_NOT_FOUND")
		if got := c.search("store=" + s.Slug).Data; len(got) != 0 {
			t.Errorf("%s: got %+v", status, got)
		}
	}
}
