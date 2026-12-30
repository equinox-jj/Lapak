//go:build integration

package main

import (
	"net/http"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/modules/catalog"
)

func TestSeedDemoProducts(t *testing.T) {
	c := newSellerClient(t)

	var service *catalog.Service
	newAPI(t, &service)

	seed := func() error { return service.SeedDemoProducts(t.Context(), uuid.MustParse(c.storeID)) }
	errs := make([]error, 2)

	var wg sync.WaitGroup
	for i := range errs { // twice at once, and once more
		wg.Go(func() { errs[i] = seed() })
	}

	wg.Wait()

	if err := seed(); err != nil || errs[0] != nil || errs[1] != nil {
		t.Fatal(err, errs)
	}

	var products, visible, matching int
	err := c.pool.QueryRow(t.Context(), `
		SELECT count(*),
		       count(*) FILTER (WHERE status = 'active' AND min_price = (
		           SELECT min(price) FROM product_variants v WHERE v.product_id = p.id)),
		       count(*) FILTER (WHERE NOT EXISTS (
		           SELECT FROM product_variants v LEFT JOIN inventory n ON n.variant_id = v.id
		           WHERE v.product_id = p.id AND n.on_hand IS DISTINCT FROM COALESCE(
		               (SELECT sum(quantity) FROM stock_movements m WHERE m.variant_id = v.id), 0)))
		FROM products p WHERE store_id = $1::uuid`, c.storeID).Scan(&products, &visible, &matching)
	if err != nil || products != 1000 || visible != 1000 || matching != 1000 {
		t.Errorf("%d products, %d visible, %d with matching stock, %v", products, visible, matching, err)
	}

	res, err := http.Get(c.products("limit=1").Data[0].Images[0].Url)
	if err != nil {
		t.Fatal(err)
	}

	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" {
		t.Errorf("image: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
}
