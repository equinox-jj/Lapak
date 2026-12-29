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

// received buys one of a variant and gets it. It returns the order.
func (p payer) received(seller sellerClient, variantID string) openapi.Order {
	p.t.Helper()
	id := p.paid(variantID, 1).Orders[0].Id
	seller.expect(seller.call("POST", "/orders/"+id+"/accept", ""), 200, "")
	seller.expect(seller.call("POST", "/orders/"+id+"/ship", shipment), 200, "")
	return p.readOrder(p.onOrder("POST", "/"+id+"/confirm-delivery"))
}

func (b buyer) review(itemID, body string) *httptest.ResponseRecorder {
	return b.send("POST", "/v1/order-items/"+itemID+"/review", b.token, body)
}

func (c *client) reviewed(w *httptest.ResponseRecorder, status int) openapi.Review {
	c.t.Helper()
	c.expect(w, status, "")

	var res openapi.ReviewResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

// reviews reads a public page. The query may be empty.
func (c *client) reviews(slug, query string) openapi.ProductReviewPageResponse {
	c.t.Helper()
	w := c.send("GET", "/v1/products/"+slug+"/reviews"+query, "", "")
	c.expect(w, 200, "")

	var res openapi.ProductReviewPageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res
}

func (c *client) rating(slug string) (average float64, count int) {
	c.t.Helper()
	w := c.send("GET", "/v1/products/"+slug, "", "")
	c.expect(w, 200, "")

	var res openapi.ProductResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	if res.Data.RatingAverage == nil {
		return 0, res.Data.RatingCount
	}

	return *res.Data.RatingAverage, res.Data.RatingCount
}

func TestReviewAndReply(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	p.exec(`UPDATE users SET full_name = 'Budi Agus Santoso' WHERE email = $1`, p.email)
	item := p.received(seller, seller.stocked("Boot", 1000, 9)).Items[0]
	if item.Review != nil {
		t.Errorf("got review %+v before there is one", item.Review)
	}

	if average, count := p.rating(item.ProductSlug); average != 0 || count != 0 {
		t.Errorf("got rating %v of %d, want none", average, count)
	}

	r := p.reviewed(p.review(item.Id, `{"rating":4,"comment":" Fits\nwell "}`), 201)
	if r.Rating != 4 || r.Comment == nil || *r.Comment != "Fits\nwell" || r.SellerReply != nil || r.CreatedAt.IsZero() {
		t.Errorf("got %+v", r)
	}

	p.expect(p.review(item.Id, `{"rating":1}`), 409, "CONFLICT")

	for _, reply := range []string{"Thanks", "Thank you"} { // the second one replaces the first
		got := seller.reviewed(seller.call("PUT", "/reviews/"+r.Id+"/reply", `{"reply":" `+reply+` "}`), 200)
		if got.SellerReply == nil || *got.SellerReply != reply || got.Id != r.Id || got.Rating != 4 {
			t.Errorf("got %+v", got)
		}
	}

	page := p.reviews(item.ProductSlug, "")
	if len(page.Data) != 1 || page.Pagination.HasMore {
		t.Fatalf("got %+v", page)
	}

	if got := page.Data[0]; got.Id != r.Id || got.AuthorName != "Budi S." || got.Rating != 4 ||
		*got.Comment != "Fits\nwell" || got.SellerReply == nil || *got.SellerReply != "Thank you" {
		t.Errorf("got %+v", got)
	}
}

func TestReviewShowsInTheOrder(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	o := p.received(seller, seller.stocked("Boot", 1000, 9))

	// The second item of the order has no review.
	p.exec(`INSERT INTO order_items (order_id, variant_id, product_name, unit_price, quantity)
		SELECT order_id, variant_id, 'Zebra', 1, 1 FROM order_items WHERE id = $1::uuid`, o.Items[0].Id)
	r := p.reviewed(p.review(o.Items[0].Id, `{"rating":5}`), 201)
	seller.expect(seller.call("PUT", "/reviews/"+r.Id+"/reply", `{"reply":"Thanks"}`), 200, "")

	for name, got := range map[string]openapi.Order{
		"buyer": p.readOrder(p.onOrder("GET", "/"+o.Id)),
		"store": seller.readOrder(seller.call("GET", "/orders/"+o.Id, "")),
	} {
		if len(got.Items) != 2 || got.Items[1].Review != nil {
			t.Fatalf("%s: got %+v", name, got.Items)
		}

		if review := got.Items[0].Review; review == nil || review.Id != r.Id || review.Rating != 5 ||
			review.Comment != nil || review.SellerReply == nil || *review.SellerReply != "Thanks" {
			t.Errorf("%s: got %+v", name, review)
		}
	}
}

func TestReviewNeedsDelivery(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	id := p.paid(seller.stocked("Boot", 1000, 9), 1).Orders[0].Id
	item := p.readOrder(p.onOrder("GET", "/"+id)).Items[0].Id

	for _, status := range []string{"awaiting_payment", "paid", "processing", "shipped", "cancelled"} {
		p.exec(`UPDATE orders SET status = $2 WHERE id = $1::uuid`, id, status)
		p.expect(p.review(item, `{"rating":5}`), 409, "CONFLICT")
	}

	p.exec(`UPDATE orders SET status = 'completed' WHERE id = $1::uuid`, id)
	p.reviewed(p.review(item, `{"rating":5}`), 201)
}

func TestReviewOnlyByTheBuyer(t *testing.T) {
	seller, p, other := newSellerClient(t), newPayer(t), newBuyer(t)
	item := p.received(seller, seller.stocked("Boot", 1000, 9)).Items[0].Id

	other.expect(other.review(item, `{"rating":1}`), 404, "ORDER_ITEM_NOT_FOUND")
	other.expect(other.review(uuid.NewString(), `{"rating":1}`), 404, "ORDER_ITEM_NOT_FOUND")
	other.expect(other.review("x", `{"rating":1}`), 404, "ORDER_ITEM_NOT_FOUND")
	seller.expect(seller.send("POST", "/v1/order-items/"+item+"/review", seller.token, `{"rating":5}`),
		404, "ORDER_ITEM_NOT_FOUND")
	p.expect(p.send("POST", "/v1/order-items/"+item+"/review", "", `{"rating":5}`), 401, "UNAUTHORIZED")

	if n := p.count(`SELECT count(*) FROM reviews WHERE order_item_id = $1::uuid`, item); n != 0 {
		t.Errorf("got %d reviews, want none", n)
	}
}

func TestReviewInput(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	item := p.received(seller, seller.stocked("Boot", 1000, 9)).Items[0].Id
	long := strings.Repeat("é", 2001)

	for _, body := range []string{
		`{}`, `{"rating":0}`, `{"rating":6}`, `{"rating":65537}`, `{"rating":5,"comment":"` + long + `"}`,
	} {
		p.expect(p.review(item, body), 422, "VALIDATION_ERROR")
	}

	p.expect(p.review(item, `{"rating":4.5}`), 400, "BAD_REQUEST")

	// A comment of only spaces is none.
	r := p.reviewed(p.review(item, `{"rating":5,"comment":"  "}`), 201)
	if r.Comment != nil {
		t.Errorf("got comment %q, want none", *r.Comment)
	}

	for _, body := range []string{`{}`, `{"reply":" "}`, `{"reply":"` + long + `"}`} {
		seller.expect(seller.call("PUT", "/reviews/"+r.Id+"/reply", body), 422, "VALIDATION_ERROR")
	}
}

func TestReplyOnlyByTheStore(t *testing.T) {
	seller, rival, p := newSellerClient(t), newSellerClient(t), newPayer(t)
	item := p.received(seller, seller.stocked("Boot", 1000, 9)).Items[0]
	r := p.reviewed(p.review(item.Id, `{"rating":1}`), 201)
	const reply = `{"reply":"Hacked"}`

	rival.expect(rival.call("PUT", "/reviews/"+r.Id+"/reply", reply), 404, "REVIEW_NOT_FOUND")
	rival.expect(rival.call("PUT", "/reviews/x/reply", reply), 404, "REVIEW_NOT_FOUND")
	path := "/v1/stores/" + seller.storeID + "/reviews/" + r.Id + "/reply"
	rival.expect(rival.send("PUT", path, rival.token, reply), 404, "STORE_NOT_FOUND")
	p.expect(p.send("PUT", path, p.token, reply), 403, "FORBIDDEN")

	if got := p.reviews(item.ProductSlug, "").Data[0]; got.SellerReply != nil {
		t.Errorf("got reply %q, want none", *got.SellerReply)
	}
}

func TestReviewsAtTheSameTime(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	item := p.received(seller, seller.stocked("Boot", 1000, 9)).Items[0]

	codes := make([]int, 10)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() { codes[i] = p.review(item.Id, `{"rating":5}`).Code })
	}
	wg.Wait()

	var created int
	for _, code := range codes {
		if code == 201 {
			created++
		} else if code != 409 {
			t.Errorf("got status %d, want 201 or 409", code)
		}
	}

	if _, count := p.rating(item.ProductSlug); created != 1 || count != 1 {
		t.Errorf("got %d created and %d counted, want 1", created, count)
	}
}

func TestReviewPagesAndAverage(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	boot := seller.stocked("Boot", 1000, 9)

	var (
		slug string
		ids  []string // newest first
	)

	for _, rating := range []string{"5", "5", "4"} {
		item := p.received(seller, boot).Items[0]
		slug = item.ProductSlug
		ids = append([]string{p.reviewed(p.review(item.Id, `{"rating":`+rating+`}`), 201).Id}, ids...)
	}

	// Reviews of another product do not count.
	other := p.received(seller, seller.stocked("Lamp", 1000, 9)).Items[0]
	p.reviewed(p.review(other.Id, `{"rating":1}`), 201)

	if average, count := p.rating(slug); average != 4.7 || count != 3 {
		t.Errorf("got rating %v of %d, want 4.7 of 3", average, count)
	}

	// Two at the same moment must not get lost between pages.
	p.exec(`UPDATE reviews SET created_at = now() WHERE id = ANY($1::uuid[])`, ids)

	var got []string
	query := "?limit=1"
	for {
		page := p.reviews(slug, query)
		if len(page.Data) != 1 || len(got) == len(ids) {
			t.Fatalf("got %+v after %d reviews", page, len(got))
		}

		got = append(got, page.Data[0].Id)
		if !page.Pagination.HasMore {
			break
		}

		query = "?limit=1&cursor=" + *page.Pagination.NextCursor
	}

	seen := map[string]bool{}
	for _, id := range got {
		seen[id] = true
	}
	for _, id := range ids {
		if !seen[id] {
			t.Errorf("review %s is on no page", id)
		}
	}

	path := "/v1/products/" + slug + "/reviews"
	p.expect(p.send("GET", path+"?cursor=x", "", ""), 422, "VALIDATION_ERROR")
	p.expect(p.send("GET", path+"?limit=101", "", ""), 422, "VALIDATION_ERROR")
}

func TestReviewsOfHiddenProducts(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	item := p.received(seller, seller.stocked("Boot", 1000, 9)).Items[0]
	path := "/v1/products/" + item.ProductSlug + "/reviews"
	seller.exec(`UPDATE products SET status = 'archived' WHERE slug = $1`, item.ProductSlug)

	// The buyer can still review it, but nobody sees that.
	p.reviewed(p.review(item.Id, `{"rating":5}`), 201)
	p.expect(p.send("GET", path, "", ""), 404, "PRODUCT_NOT_FOUND")
	p.expect(p.send("GET", "/v1/products/"+uuid.NewString()+"/reviews", "", ""), 404, "PRODUCT_NOT_FOUND")

	seller.exec(`UPDATE products SET status = 'active' WHERE slug = $1`, item.ProductSlug)
	seller.exec(`UPDATE stores SET status = 'suspended' WHERE id = $1::uuid`, seller.storeID)
	p.expect(p.send("GET", path, "", ""), 404, "PRODUCT_NOT_FOUND")
}
