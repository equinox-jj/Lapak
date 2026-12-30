//go:build integration

package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

func (c sellerClient) summary(from, to string) openapi.StoreSummary {
	c.t.Helper()
	w := c.call("GET", "/summary?from="+from+"&to="+to, "")
	c.expect(w, 200, "")

	var res openapi.StoreSummaryResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

// sales lists the days and products of a summary.
func sales(s openapi.StoreSummary) string {
	parts := []string{fmt.Sprint(s.Orders, " ", s.Revenue.Amount)}
	for _, d := range s.Days {
		parts = append(parts, fmt.Sprint(d.Date.Format("01-02"), " ", d.Orders, " ", d.Revenue.Amount))
	}

	for _, p := range s.TopProducts {
		parts = append(parts, fmt.Sprint(p.Name, " ", p.Units, " ", p.Sales.Amount))
	}

	return strings.Join(parts, ", ")
}

func TestStoreSummary(t *testing.T) {
	seller, seller2, p := newSellerClient(t), newSellerClient(t), newPayer(t)
	boot, lamp := seller.stocked("Boot", 1000, 50), seller.stocked("Lamp", 5000, 50)

	// placed makes an order look like it was made at this time, and returns its total.
	placed := func(o openapi.CheckoutOrder, at string) int {
		p.exec(`UPDATE orders SET created_at = $2::timestamptz WHERE id = $1::uuid`, o.Id, at)
		total, err := strconv.Atoi(o.Total.Amount)
		if err != nil {
			t.Fatal(err)
		}

		return total
	}

	// Days start at midnight in Jakarta, which is 17:00 UTC.
	before := placed(p.paid(boot, 1).Orders[0], "2026-03-01T16:59:59Z")
	first := placed(p.paid(boot, 2).Orders[0], "2026-03-01T17:00:00Z") +
		placed(p.paid(boot, 3).Orders[0], "2026-03-02T05:00:00Z")
	last := placed(p.paid(lamp, 1).Orders[0], "2026-03-04T16:59:59Z")
	placed(p.paid(lamp, 1).Orders[0], "2026-03-04T17:00:00Z")

	// None of these count. The unpaid one is last, because it stays in the cart.
	placed(p.paid(seller2.stocked("Boot", 1000, 5), 1).Orders[0], "2026-03-02T05:00:00Z")
	cancelled := p.paid(boot, 1).Orders[0]
	placed(cancelled, "2026-03-02T05:00:00Z")
	p.readOrder(p.onOrder("POST", "/"+cancelled.Id+"/cancel"))
	placed(p.ordered(boot, 1).Orders[0], "2026-03-02T05:00:00Z")

	// Products show their price at purchase time.
	seller.exec(`UPDATE product_variants SET price = 9 WHERE id = $1::uuid`, boot)
	want := fmt.Sprintf("3 %d, 03-02 2 %d, 03-03 0 0, 03-04 1 %d, Boot 5 5000, Lamp 1 5000", first+last, first, last)
	got := seller.summary("2026-03-02", "2026-03-04")
	if sales(got) != want {
		t.Errorf("got %s, want %s", sales(got), want)
	}

	if got.TopProducts[0].ImageUrl == nil || got.TopProducts[0].Slug == "" {
		t.Errorf("got %+v", got.TopProducts[0])
	}

	want = fmt.Sprintf("1 %d, 03-01 1 %d, Boot 1 1000", before, before)
	if got := sales(seller.summary("2026-03-01", "2026-03-01")); got != want {
		t.Errorf("got %s, want %s", got, want)
	}

	if got := sales(seller2.summary("2026-03-01", "2026-03-01")); got != "0 0, 03-01 0 0" {
		t.Errorf("got %s", got)
	}
}

func TestSummarySubtractsDiscounts(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	p.cart(p.set(seller.stocked("Boot", 1000, 5), 2))
	c := p.checkout(p.order(uuid.NewString(), with(seller.offer(`"percentOff":10`))), 201)
	if _, event := p.started(c); p.report(event) != 200 {
		t.Fatal("the webhook failed")
	}

	p.exec(`UPDATE orders SET created_at = '2026-03-02T05:00:00Z' WHERE id = $1::uuid`, c.Orders[0].Id)
	if c.Orders[0].Discount.Amount != "200" {
		t.Errorf("got %+v", c.Orders[0])
	}

	total := c.Orders[0].Total.Amount
	got := sales(seller.summary("2026-03-02", "2026-03-02"))
	if want := "1 " + total + ", 03-02 1 " + total + ", Boot 2 2000"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestSummaryRefusals(t *testing.T) {
	seller, seller2 := newSellerClient(t), newSellerClient(t)
	for _, query := range []string{"", "?from=2026-03-01", "?from=2026-03-01&to=x", "?from=2026-02-30&to=2026-03-01"} {
		seller.expect(seller.call("GET", "/summary"+query, ""), 400, "BAD_REQUEST")
	}

	for _, query := range []string{"?from=2026-03-02&to=2026-03-01", "?from=2025-03-01&to=2026-03-02"} {
		seller.expect(seller.call("GET", "/summary"+query, ""), 422, "VALIDATION_ERROR")
	}

	if days := seller.summary("2025-03-01", "2026-03-01").Days; len(days) != 366 {
		t.Errorf("got %d days", len(days))
	}

	const query = "/summary?from=2026-03-01&to=2026-03-01"
	seller.expect(seller.send("GET", "/v1/stores/"+seller2.storeID+query, seller.token, ""), 404, "STORE_NOT_FOUND")
	seller.expect(seller.send("GET", "/v1/stores/"+seller.storeID+query, "", ""), 401, "UNAUTHORIZED")
}
