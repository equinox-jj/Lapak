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

func newCategoryName() string { return "Category " + uuid.NewString() }

func (c roleClient) categories(method, id, body string) *httptest.ResponseRecorder {
	path := "/v1/admin/categories"
	if id != "" {
		path += "/" + id
	}

	return c.send(method, path, c.token, body)
}

func (c roleClient) category(w *httptest.ResponseRecorder, status int) openapi.Category {
	c.t.Helper()
	c.expect(w, status, "")

	var res openapi.CategoryResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c roleClient) addCategory(name, parentID string) openapi.Category {
	c.t.Helper()
	return c.category(c.categories("POST", "", `{"name":"`+name+`","parentId":"`+parentID+`"}`), 201)
}

// tree reads the public tree as a guest.
func (c *client) tree() []openapi.CategoryNode {
	c.t.Helper()
	w := c.send("GET", "/v1/categories", "", "")
	c.expect(w, 200, "")

	var res openapi.CategoryTreeResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

// findCategory looks among the nodes themselves, not below them.
func findCategory(nodes []openapi.CategoryNode, id string) *openapi.CategoryNode {
	for i := range nodes {
		if nodes[i].Id == id {
			return &nodes[i]
		}
	}

	return nil
}

func TestCategoryTree(t *testing.T) {
	c := newRoleClient(t, "admin")
	name := newCategoryName()
	root := c.addCategory(" "+name+" ", "")
	if root.Name != name || root.ParentId != nil || root.Slug != strings.ToLower(strings.ReplaceAll(name, " ", "-")) {
		t.Errorf("got %+v", root)
	}

	shoes, bags := c.addCategory("shoes", root.Id), c.addCategory("Bags", root.Id)
	boots := c.addCategory("Boots", shoes.Id)
	if shoes.Slug != root.Slug+"-shoes" || *shoes.ParentId != root.Id || boots.Slug != shoes.Slug+"-boots" {
		t.Errorf("got %+v and %+v", shoes, boots)
	}

	node := findCategory(c.tree(), root.Id)
	if node == nil || node.Name != name || node.Slug != root.Slug {
		t.Fatalf("got %+v", node)
	}

	// By name, whatever the letter case.
	if len(node.Children) != 2 || node.Children[0].Id != bags.Id || node.Children[1].Id != shoes.Id {
		t.Fatalf("got %+v", node.Children)
	}

	if deep := node.Children[1].Children; len(deep) != 1 || deep[0].Id != boots.Id || deep[0].Children == nil {
		t.Errorf("got %+v", deep)
	}

	if findCategory(c.tree(), shoes.Id) != nil {
		t.Error("a subcategory is also at the top")
	}
}

func TestUpdateCategory(t *testing.T) {
	c := newRoleClient(t, "admin")
	a, b := c.addCategory(newCategoryName(), ""), c.addCategory(newCategoryName(), "")
	child := c.addCategory("Shoes", a.Id)

	renamed := c.category(c.categories("PATCH", child.Id, `{"name":"Boots"}`), 200)
	if renamed.Name != "Boots" || renamed.Slug != child.Slug || *renamed.ParentId != a.Id {
		t.Errorf("got %+v", renamed)
	}

	moved := c.category(c.categories("PATCH", child.Id, `{"parentId":"`+b.Id+`"}`), 200)
	if moved.Name != "Boots" || *moved.ParentId != b.Id {
		t.Errorf("got %+v", moved)
	}

	// The old link is still in use, so a new category gets another one.
	if again := c.addCategory("Shoes", a.Id); again.Slug == child.Slug || !strings.HasPrefix(again.Slug, child.Slug) {
		t.Errorf("got %+v", again)
	}

	if top := c.category(c.categories("PATCH", b.Id, `{"parentId":""}`), 200); top.ParentId != nil {
		t.Errorf("got %+v", top)
	}

	for _, parentID := range []string{b.Id, child.Id} { // itself, and one below it
		c.expect(c.categories("PATCH", b.Id, `{"parentId":"`+parentID+`"}`), 422, "VALIDATION_ERROR")
	}

	log := c.auditLogs("entity=category:" + child.Id).Data
	if len(log) != 3 || log[0].Action != "category.update" || log[2].Action != "category.create" {
		t.Fatalf("got %+v", log)
	}

	if before, after := *log[0].Changes.Before, *log[0].Changes.After; before["parentId"] != a.Id ||
		after["parentId"] != b.Id || after["name"] != "Boots" {
		t.Errorf("before %v, after %v", before, after)
	}
}

func TestDeleteCategory(t *testing.T) {
	c := newRoleClient(t, "admin")
	parent := c.addCategory(newCategoryName(), "")
	child := c.addCategory("Shoes", parent.Id)
	c.expect(c.categories("DELETE", parent.Id, ""), 409, "CONFLICT")

	c.exec(`INSERT INTO products (store_id, category_id, name, slug) VALUES ($1::uuid, $2::uuid, 'Boot', $3)`,
		c.newStore(), child.Id, uuid.NewString())
	c.expect(c.categories("DELETE", child.Id, ""), 409, "CONFLICT")
	c.exec(`DELETE FROM products WHERE category_id = $1::uuid`, child.Id)

	c.expect(c.categories("DELETE", child.Id, ""), 204, "")
	c.expect(c.categories("DELETE", child.Id, ""), 404, "CATEGORY_NOT_FOUND")
	c.expect(c.categories("DELETE", parent.Id, ""), 204, "")
	if findCategory(c.tree(), parent.Id) != nil {
		t.Error("a deleted category is still in the tree")
	}

	log := c.auditLogs("entity=category:" + child.Id).Data
	if len(log) != 2 || log[0].Action != "category.delete" || log[0].Changes.After != nil {
		t.Errorf("got %+v", log)
	}
}

func TestCategoryRefusals(t *testing.T) {
	c := newRoleClient(t, "admin")
	name := newCategoryName()
	root := c.addCategory(name, "")
	c.addCategory("Shoes", root.Id)
	bags := c.addCategory("Bags", root.Id)

	c.expect(c.categories("POST", "", `{"name":"`+strings.ToUpper(name)+`"}`), 409, "CONFLICT")
	c.expect(c.categories("POST", "", `{"name":"SHOES","parentId":"`+root.Id+`"}`), 409, "CONFLICT")
	c.expect(c.categories("PATCH", bags.Id, `{"name":"shoes"}`), 409, "CONFLICT")

	for _, body := range []string{`{}`, `{"name":" "}`, `{"name":"` + strings.Repeat("x", 61) + `"}`} {
		c.expect(c.categories("POST", "", body), 422, "VALIDATION_ERROR")
	}

	c.expect(c.categories("PATCH", bags.Id, `{"name":""}`), 422, "VALIDATION_ERROR")
	for _, id := range []string{uuid.NewString(), "nonsense"} {
		c.expect(c.categories("POST", "", `{"name":"x","parentId":"`+id+`"}`), 404, "CATEGORY_NOT_FOUND")
		c.expect(c.categories("PATCH", bags.Id, `{"parentId":"`+id+`"}`), 404, "CATEGORY_NOT_FOUND")
		c.expect(c.categories("PATCH", id, `{"name":"x"}`), 404, "CATEGORY_NOT_FOUND")
		c.expect(c.categories("DELETE", id, ""), 404, "CATEGORY_NOT_FOUND")
	}

	if c.addCategory("鞋", root.Id).Slug == "" || c.addCategory("包", root.Id).Slug == "" {
		t.Error("a name without Latin letters has no slug")
	}
}

// Two moves that are fine alone must not put two categories inside each other.
func TestConcurrentMovesMakeNoLoop(t *testing.T) {
	c := newRoleClient(t, "admin")
	for range 5 {
		a, b := c.addCategory(newCategoryName(), ""), c.addCategory(newCategoryName(), "")
		codes := make([]int, 2)

		var wg sync.WaitGroup
		wg.Go(func() { codes[0] = c.categories("PATCH", a.Id, `{"parentId":"`+b.Id+`"}`).Code })
		wg.Go(func() { codes[1] = c.categories("PATCH", b.Id, `{"parentId":"`+a.Id+`"}`).Code })
		wg.Wait()

		if codes[0]+codes[1] != 200+422 {
			t.Fatalf("status codes %v", codes)
		}
	}
}
