//go:build integration

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/modules/inventory"
)

func (c sellerClient) adjust(variantID string, delta int, reason string) *httptest.ResponseRecorder {
	return c.call("POST", "/inventory/"+variantID+"/adjust", fmt.Sprintf(`{"delta":%d,"reason":%q}`, delta, reason))
}

func (c sellerClient) stockItem(w *httptest.ResponseRecorder) openapi.StockItem {
	c.t.Helper()
	c.expect(w, 200, "")

	var res openapi.StockItemResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c sellerClient) stockPage(query string) openapi.StockPageResponse {
	c.t.Helper()
	w := c.call("GET", "/inventory?"+query, "")
	c.expect(w, 200, "")

	var res openapi.StockPageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res
}

// movements returns the recorded quantities and reasons, oldest first.
func (c sellerClient) movements(variantID string) string {
	c.t.Helper()
	var list string
	err := c.pool.QueryRow(c.t.Context(), `SELECT COALESCE(string_agg(quantity || ' ' || reason, ', ' ORDER BY id), '')
		FROM stock_movements WHERE variant_id = $1::uuid`, variantID).Scan(&list)
	if err != nil {
		c.t.Fatal(err)
	}

	return list
}

// alerts returns the available units in each low-stock event, oldest first.
func (c sellerClient) alerts(variantID string) string {
	c.t.Helper()
	var list string
	err := c.pool.QueryRow(c.t.Context(), `SELECT COALESCE(string_agg(payload->>'available', ' ' ORDER BY id), '')
		FROM outbox_events WHERE topic = 'inventory.low_stock' AND payload->>'variantId' = $1`, variantID).Scan(&list)
	if err != nil {
		c.t.Fatal(err)
	}

	return list
}

// levels returns the units on hand and reserved.
func (c sellerClient) levels(variantID string) (onHand, reserved int) {
	c.t.Helper()
	err := c.pool.QueryRow(c.t.Context(), `SELECT on_hand, reserved FROM inventory WHERE variant_id = $1::uuid`,
		variantID).Scan(&onHand, &reserved)
	if err != nil {
		c.t.Fatal(err)
	}

	return onHand, reserved
}

func TestAdjustStock(t *testing.T) {
	c, other := newSellerClient(t), newSellerClient(t)
	p := c.addProduct("Boot", variantJSON(newSKU()))
	id := p.Variants[0].Id

	c.stockItem(c.adjust(id, 10, "restock"))
	got := c.stockItem(c.adjust(id, 5, "restock"))
	if got.OnHand != 15 || got.Available != 15 || got.VariantId != id || got.Sku != p.Variants[0].Sku ||
		got.ProductId != p.Id || got.ProductName != "Boot" || got.Attributes["size"] != "42" {
		t.Errorf("got %+v", got)
	}

	c.stock(id, 15, 3)
	c.expect(c.adjust(id, -13, "adjustment"), 409, "INSUFFICIENT_STOCK")
	if got := c.stockItem(c.adjust(id, -12, "adjustment")); got.OnHand != 3 || got.Available != 0 {
		t.Errorf("got %+v", got)
	}

	if got, want := c.movements(id), "10 restock, 5 restock, -12 adjustment"; got != want {
		t.Errorf("movements %q, want %q", got, want)
	}

	c.expect(c.adjust(id, 1_000_000, "restock"), 409, "CONFLICT")

	for _, body := range []string{
		`{"delta":0,"reason":"restock"}`,
		`{"delta":-1,"reason":"restock"}`,
		`{"delta":1,"reason":"sale"}`,
		`{"delta":1000001,"reason":"restock"}`,
		`{"delta":-1000001,"reason":"adjustment"}`,
		`{}`,
	} {
		c.expect(c.call("POST", "/inventory/"+id+"/adjust", body), 422, "VALIDATION_ERROR")
	}

	c.expect(other.adjust(id, 1, "restock"), 404, "VARIANT_NOT_FOUND")
	c.expect(c.adjust(uuid.NewString(), 1, "restock"), 404, "VARIANT_NOT_FOUND")
	c.expect(c.adjust("x", 1, "restock"), 404, "VARIANT_NOT_FOUND")
	if onHand, _ := c.levels(id); onHand != 3 {
		t.Errorf("refused changes left %d on hand", onHand)
	}
}

func TestListStock(t *testing.T) {
	c, other := newSellerClient(t), newSellerClient(t)
	other.addProduct("Other", variantJSON(newSKU()))
	b := c.addProduct("B", variantJSON("B1-"+uuid.NewString()), variantJSON("B2-"+uuid.NewString()))
	a := c.addProduct("A", variantJSON("A1-"+uuid.NewString()))
	archived := c.addProduct("C", variantJSON("C1-"+uuid.NewString()))
	c.product(c.setProductStatus(archived.Id, "archived"), 200)

	c.stock(a.Variants[0].Id, 6, 0)
	c.stock(b.Variants[0].Id, 100, 95) // low, because of the reserved units

	skus := func(res openapi.StockPageResponse) string {
		list := make([]string, len(res.Data))
		for i, s := range res.Data {
			list[i], _, _ = strings.Cut(s.Sku, "-")
		}

		return strings.Join(list, " ")
	}

	if got := skus(c.stockPage("")); got != "A1 B1 B2" {
		t.Errorf("got %q", got)
	}

	if got := skus(c.stockPage("lowStock=true")); got != "B1 B2" {
		t.Errorf("low: got %q", got)
	}

	first := c.stockPage("limit=2")
	if got := skus(first); got != "A1 B1" || !first.Pagination.HasMore {
		t.Fatalf("got %q %+v", got, first.Pagination)
	}

	second := c.stockPage("limit=2&cursor=" + *first.Pagination.NextCursor)
	if got := skus(second); got != "B2" || second.Pagination.HasMore {
		t.Errorf("got %q %+v", got, second.Pagination)
	}

	c.expect(c.call("GET", "/inventory?cursor=x&limit=0", ""), 422, "VALIDATION_ERROR")
	c.expect(c.send("GET", "/v1/stores/"+other.storeID+"/inventory", c.token, ""), 404, "STORE_NOT_FOUND")
}

func TestLowStockThreshold(t *testing.T) {
	c := newSellerClient(t)
	v := c.addProduct("Boot", variantJSON(newSKU())).Variants[0]
	if v.LowStockThreshold != 5 {
		t.Errorf("starts at %d", v.LowStockThreshold)
	}

	set := func(threshold string) *httptest.ResponseRecorder {
		return c.call("PATCH", "/variants/"+v.Id, `{"lowStockThreshold":`+threshold+`}`)
	}

	if got := c.variant(set("2"), 200); got.LowStockThreshold != 2 || got.Price != v.Price {
		t.Errorf("got %+v", got)
	}

	if got := c.products("").Data[0].Variants[0]; got.LowStockThreshold != 2 {
		t.Errorf("got %+v", got)
	}

	c.expect(set("-1"), 422, "VALIDATION_ERROR")
	c.expect(set("1000001"), 422, "VALIDATION_ERROR")

	// One alert each time stock falls to the threshold, not while it stays low.
	for _, delta := range []int{4, -1, -1, -1, 5, -5} {
		c.stockItem(c.adjust(v.Id, delta, "adjustment"))
	}

	if got := c.alerts(v.Id); got != "2 1" {
		t.Errorf("alerts %q", got)
	}
}

func TestReserveStock(t *testing.T) {
	c := newSellerClient(t)
	var service *inventory.Service
	newAPI(t, &service)

	p := c.addProduct("Boot", variantJSON(newSKU()), variantJSON(newSKU()))
	a, b := p.Variants[0].Id, p.Variants[1].Id
	c.stock(a, 10, 0)
	c.stock(b, 4, 0)

	items := func(quantityA, quantityB int) []inventory.Item {
		return []inventory.Item{
			{VariantID: uuid.MustParse(a), Quantity: quantityA},
			{VariantID: uuid.MustParse(b), Quantity: quantityB},
		}
	}
	inTx := func(do func(pgx.Tx) error) error { return pgx.BeginFunc(t.Context(), c.pool, do) }
	reserve := func(items []inventory.Item) error {
		return inTx(func(tx pgx.Tx) error { return service.Reserve(t.Context(), tx, items) })
	}
	check := func(step string, want ...int) {
		t.Helper()
		onHandA, reservedA := c.levels(a)
		onHandB, reservedB := c.levels(b)
		if got := []int{onHandA, reservedA, onHandB, reservedB}; fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: got %v, want %v", step, got, want)
		}
	}

	if err := reserve(items(3, 5)); !errors.Is(err, inventory.ErrInsufficientStock) {
		t.Errorf("got %v", err)
	}

	check("all or nothing", 10, 0, 4, 0)

	if err := reserve(items(6, 2)); err != nil {
		t.Fatal(err)
	}

	check("reserved", 10, 6, 4, 2)
	if got := c.alerts(a); got != "4" {
		t.Errorf("alerts %q", got)
	}

	if err := inTx(func(tx pgx.Tx) error { return service.Release(t.Context(), tx, items(2, 1)) }); err != nil {
		t.Fatal(err)
	}

	check("released", 10, 4, 4, 1)

	ref := uuid.New()
	consume := func() error {
		return inTx(func(tx pgx.Tx) error { return service.Consume(t.Context(), tx, ref, items(4, 1)) })
	}
	if err := consume(); err != nil {
		t.Fatal(err)
	}

	check("consumed", 6, 0, 3, 0)
	if got := c.movements(a); got != "-4 sale" {
		t.Errorf("movements %q", got)
	}

	if consume() == nil || reserve(items(-1, 1)) == nil {
		t.Error("consumed units that were not reserved, or reserved a negative number")
	}

	check("refused", 6, 0, 3, 0)
}

func TestConcurrentReservationsNeverOversell(t *testing.T) {
	const buyers, units = 200, 10

	c := newSellerClient(t)
	var service *inventory.Service
	newAPI(t, &service)

	p := c.addProduct("Boot", variantJSON(newSKU()), variantJSON(newSKU()))
	a, b := uuid.MustParse(p.Variants[0].Id), uuid.MustParse(p.Variants[1].Id)
	c.stock(a.String(), units, 0)
	c.stock(b.String(), units, 0)

	var (
		wg       sync.WaitGroup
		reserved atomic.Int32
	)

	for i := range buyers {
		// Opposite orders would deadlock if the service did not sort them.
		items := []inventory.Item{{VariantID: a, Quantity: 1}, {VariantID: b, Quantity: 1}}
		if i%2 == 0 {
			items[0], items[1] = items[1], items[0]
		}

		wg.Go(func() {
			err := pgx.BeginFunc(t.Context(), c.pool, func(tx pgx.Tx) error {
				if err := service.Reserve(t.Context(), tx, items); err != nil {
					return err
				}

				time.Sleep(time.Millisecond) // the rest of a checkout
				return nil
			})
			if err == nil {
				reserved.Add(1)
			} else if !errors.Is(err, inventory.ErrInsufficientStock) {
				t.Error(err)
			}
		})
	}

	wg.Wait()

	if got := reserved.Load(); got != units {
		t.Errorf("%d buyers got one of %d units", got, units)
	}

	for _, id := range []uuid.UUID{a, b} {
		if onHand, held := c.levels(id.String()); onHand != units || held != units {
			t.Errorf("on hand %d, reserved %d", onHand, held)
		}

		if got := c.alerts(id.String()); got != "5" {
			t.Errorf("alerts %q", got)
		}
	}
}
