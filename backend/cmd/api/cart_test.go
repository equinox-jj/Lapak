//go:build integration

package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

// shopper is a signed-in user, or a guest when token is empty.
type shopper struct {
	*client
	token string
	guest string
}

func (c *client) guestShopper() shopper { return shopper{client: c, guest: uuid.NewString()} }

func newShopper(t *testing.T) shopper {
	t.Helper()
	c := newClient(t)
	return shopper{client: c, token: c.tokens(c.login(c.email, password)).AccessToken}
}

func (s shopper) call(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/v1/cart"+path, strings.NewReader(body))
	req.RemoteAddr = s.ip + ":1234"
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}

	if s.guest != "" {
		req.Header.Set("X-Guest-Token", s.guest)
	}

	w := httptest.NewRecorder()
	s.engine.ServeHTTP(w, req)
	return w
}

func (s shopper) set(variantID string, quantity int) *httptest.ResponseRecorder {
	return s.call("PUT", "/items/"+variantID, fmt.Sprintf(`{"quantity":%d}`, quantity))
}

func (s shopper) merge(guestToken string) *httptest.ResponseRecorder {
	return s.call("POST", "/merge", `{"guestToken":"`+guestToken+`"}`)
}

func (s shopper) cart(w *httptest.ResponseRecorder) openapi.Cart {
	s.t.Helper()
	s.expect(w, 200, "")

	var res openapi.CartResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		s.t.Fatal(err)
	}

	if res.Data.Stores == nil {
		s.t.Error("stores is null")
	}

	return res.Data
}

// quantities returns the first word of each product's name with its quantity.
func quantities(cart openapi.Cart) string {
	var list []string
	for _, s := range cart.Stores {
		for _, i := range s.Items {
			name, _, _ := strings.Cut(i.ProductName, " ")
			list = append(list, fmt.Sprint(name, ":", i.Quantity))
		}
	}

	return strings.Join(list, " ")
}

// stocked returns the only variant of a visible product with this many units.
func (c sellerClient) stocked(name string, price, units int) string {
	c.t.Helper()
	id := c.publish(name, price).Variants[0].Id
	c.stock(id, units, 0)
	return id
}

func TestCart(t *testing.T) {
	seller, seller2 := newSellerClient(t), newSellerClient(t)
	seller.exec(`UPDATE stores SET name = 'A ' || name WHERE id = $1::uuid`, seller.storeID)
	seller.exec(`UPDATE stores SET name = 'B ' || name WHERE id = $1::uuid`, seller2.storeID)
	boot, mug := seller.stocked("Boot", 1000, 5), seller.stocked("Mug", 200, 5)
	lamp := seller2.stocked("Lamp", 30, 5)

	for name, s := range map[string]shopper{"user": newShopper(t), "guest": seller.guestShopper()} {
		empty := s.cart(s.call("GET", "", ""))
		if len(empty.Stores) != 0 || empty.ItemCount != 0 || empty.Subtotal.Amount != "0" {
			t.Errorf("%s: a new cart has %+v", name, empty)
		}

		s.cart(s.set(lamp, 1))
		s.cart(s.set(mug, 1))
		s.cart(s.set(boot, 5))
		got := s.cart(s.set(boot, 2)) // replaces the quantity
		if quantities(got) != "Boot:2 Mug:1 Lamp:1" || got.ItemCount != 4 || got.Subtotal.Amount != "2230" {
			t.Fatalf("%s: got %+v", name, got)
		}

		if len(got.Stores) != 2 || got.Stores[0].Store.Id != seller.storeID ||
			got.Stores[0].Subtotal.Amount != "2200" || got.Stores[1].Subtotal.Amount != "30" {
			t.Errorf("%s: got %+v", name, got.Stores)
		}

		item := got.Stores[0].Items[0]
		if item.VariantId != boot || item.Price.Amount != "1000" || item.Total.Amount != "2000" || !item.IsSold ||
			item.Available != 5 || item.ImageUrl == nil || item.Attributes["size"] != "42" {
			t.Errorf("%s: got %+v", name, item)
		}

		s.cart(s.call("DELETE", "/items/"+lamp, ""))
		if got := s.cart(s.call("DELETE", "/items/"+lamp, "")); quantities(got) != "Boot:2 Mug:1" {
			t.Errorf("%s: got %+v", name, got)
		}
	}

	// Adding to a cart reserves nothing.
	if _, reserved := seller.levels(boot); reserved != 0 {
		t.Errorf("%d reserved", reserved)
	}
}

func TestCartRefusals(t *testing.T) {
	seller := newSellerClient(t)
	boot := seller.stocked("Boot", 1000, 5)
	seller.stock(boot, 5, 2)
	s := seller.guestShopper()

	w := s.set(boot, 4)
	s.expect(w, 409, "INSUFFICIENT_STOCK")
	if !strings.Contains(w.Body.String(), "Only 3 left.") {
		t.Errorf("got %s", w.Body)
	}

	for _, quantity := range []int{-1, 0, 1001} {
		s.expect(s.set(boot, quantity), 422, "VALIDATION_ERROR")
	}

	s.expect(s.set(uuid.NewString(), 1), 404, "VARIANT_NOT_FOUND")
	s.expect(s.set("x", 1), 404, "VARIANT_NOT_FOUND")

	draft := seller.addProduct("Draft", variantJSON(newSKU())).Variants[0].Id
	seller.stock(draft, 5, 0)
	s.expect(s.set(draft, 1), 409, "ITEM_UNAVAILABLE")

	own := shopper{client: seller.client, token: seller.token}
	own.expect(own.set(boot, 1), 409, "ITEM_UNAVAILABLE")

	for _, token := range []string{"", "short", strings.Repeat("a", 31) + "%"} {
		bad := shopper{client: seller.client, guest: token}
		bad.expect(bad.call("GET", "", ""), 422, "VALIDATION_ERROR")
		bad.expect(bad.set(boot, 1), 422, "VALIDATION_ERROR")
	}

	// A bad access token is not a guest, or an expired login would change
	// another cart.
	expired := shopper{client: seller.client, token: "x", guest: s.guest}
	expired.expect(expired.call("GET", "", ""), 401, "UNAUTHORIZED")
	s.expect(s.merge(uuid.NewString()), 401, "UNAUTHORIZED")

	if got := s.cart(s.call("GET", "", "")); len(got.Stores) != 0 {
		t.Errorf("refused items are in the cart: %+v", got)
	}

	s.exec(`WITH c AS (INSERT INTO carts (guest_token) VALUES ('full-' || $1::text) RETURNING id), v AS (
			INSERT INTO product_variants (product_id, sku, price)
			SELECT product_id, gen_random_uuid()::text, 1 FROM product_variants, generate_series(1, 100)
			WHERE id = $1::uuid RETURNING id
		) INSERT INTO cart_items (cart_id, variant_id, quantity) SELECT c.id, v.id, 1 FROM c, v`, boot)
	s.cart(s.set(boot, 1))
	s.exec(`UPDATE cart_items SET cart_id = (
			SELECT cart_id FROM cart_items i JOIN carts c ON c.id = i.cart_id
			WHERE variant_id = $1::uuid AND c.guest_token NOT LIKE 'full-%')
		WHERE cart_id = (SELECT id FROM carts WHERE guest_token = 'full-' || $1::text)`, boot)
	s.expect(s.set(seller.stocked("Mug", 1, 5), 1), 409, "CONFLICT")
}

func TestCartFollowsTheCatalog(t *testing.T) {
	seller := newSellerClient(t)
	p := seller.publish("Boot", 1000)
	id := p.Variants[0].Id
	seller.stock(id, 5, 0)
	s := seller.guestShopper()
	s.cart(s.set(id, 5))

	seller.variant(seller.call("PATCH", "/variants/"+id, `{"price":{"amount":"700","currency":"IDR"}}`), 200)
	seller.stock(id, 3, 0)
	got := s.cart(s.call("GET", "", ""))
	if item := got.Stores[0].Items[0]; item.Price.Amount != "700" || item.Available != 3 || item.Quantity != 5 {
		t.Errorf("got %+v", item)
	}

	seller.product(seller.setProductStatus(p.Id, "archived"), 200)
	got = s.cart(s.call("GET", "", ""))
	if item := got.Stores[0].Items[0]; item.IsSold || item.Available != 0 || got.Subtotal.Amount != "0" {
		t.Errorf("got %+v", got)
	}
}

func TestMergeCarts(t *testing.T) {
	seller, user := newSellerClient(t), newShopper(t)
	guest := user.guestShopper()

	a, b, c := seller.stocked("A", 1, 5), seller.stocked("B", 1, 5), seller.stocked("C", 1, 5)
	d, e, f := seller.stocked("D", 1, 5), seller.stocked("E", 1, 5), seller.publish("F", 1)
	seller.stock(f.Variants[0].Id, 5, 0)

	for id, quantity := range map[string]int{a: 1, b: 4, d: 2} {
		user.cart(user.set(id, quantity))
	}

	for id, quantity := range map[string]int{a: 2, b: 4, c: 3, d: 1, e: 1, f.Variants[0].Id: 1} {
		guest.cart(guest.set(id, quantity))
	}

	seller.stock(c, 2, 0) // fewer than the guest wants
	seller.stock(d, 0, 0) // sold out, and the user already has some
	seller.stock(e, 0, 0)
	seller.product(seller.setProductStatus(f.Id, "archived"), 200)

	const want = "A:3 B:5 C:2 D:2"
	if got := quantities(user.cart(user.merge(guest.guest))); got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	if got := quantities(user.cart(user.merge(guest.guest))); got != want {
		t.Errorf("again: got %q, want %q", got, want)
	}

	if got := guest.cart(guest.call("GET", "", "")); len(got.Stores) != 0 {
		t.Errorf("the guest still has %+v", got)
	}

	// The cart is the same on another device.
	phone := shopper{client: user.client, token: user.tokens(user.login(user.email, password)).AccessToken}
	if got := quantities(phone.cart(phone.call("GET", "", ""))); got != want {
		t.Errorf("other device: got %q, want %q", got, want)
	}

	user.expect(user.merge("short"), 422, "VALIDATION_ERROR")

	// Sellers cannot get their own products into their cart by merging.
	guest.cart(guest.set(a, 1))
	own := shopper{client: seller.client, token: seller.token}
	if got := own.cart(own.merge(guest.guest)); len(got.Stores) != 0 {
		t.Errorf("own store: got %+v", got)
	}
}

func TestMergeAtTheSameTime(t *testing.T) {
	seller, user := newSellerClient(t), newShopper(t)
	guest := user.guestShopper()
	id := seller.stocked("Boot", 1, 100)
	guest.cart(guest.set(id, 3))

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if w := user.merge(guest.guest); w.Code != 200 {
				t.Errorf("got %d %s", w.Code, w.Body)
			}
		})
	}

	wg.Wait()

	if got := quantities(user.cart(user.call("GET", "", ""))); got != "Boot:3" {
		t.Errorf("got %q", got)
	}
}

func TestMergeIntoAnAlmostFullCart(t *testing.T) {
	seller, user := newSellerClient(t), newShopper(t)
	guest := user.guestShopper()
	first := seller.stocked("A", 1, 5)
	user.cart(user.set(first, 1))
	user.exec(`WITH v AS (
			INSERT INTO product_variants (product_id, sku, price)
			SELECT product_id, gen_random_uuid()::text, 1 FROM product_variants, generate_series(1, 98)
			WHERE id = $1::uuid RETURNING id
		), n AS (
			INSERT INTO inventory (variant_id) SELECT id FROM v
		) INSERT INTO cart_items (cart_id, variant_id, quantity)
		SELECT i.cart_id, v.id, 1 FROM v, cart_items i WHERE i.variant_id = $1::uuid`, first)

	guest.cart(guest.set(seller.stocked("B", 1, 5), 1))
	guest.cart(guest.set(seller.stocked("C", 1, 5), 1))
	if got := user.cart(user.merge(guest.guest)); got.ItemCount != 100 {
		t.Errorf("got %d items", got.ItemCount)
	}
}
