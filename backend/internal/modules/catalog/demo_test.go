package catalog

import (
	"testing"

	"github.com/google/uuid"
)

func TestDemoProducts(t *testing.T) {
	products := makeDemoProducts(uuid.New())
	seen := map[string]bool{}
	colors := map[string]map[string]bool{}
	soldOut := 0
	for _, p := range products {
		inStock := int32(0)
		for i, v := range p.variants {
			if seen[v.SKU] || v.Price < 1000 || v.Price%1000 != 0 || v.WeightGrams < 1 {
				t.Errorf("%s: got %+v", p.name, v)
			}

			seen[v.SKU] = true
			inStock += p.stock[i]
		}

		if inStock == 0 {
			soldOut++
		}

		if seen[p.name] || seen[p.imageKey] || len(p.variants) == 0 || len(p.variants) != len(p.stock) {
			t.Errorf("got %+v", p)
		}

		seen[p.name], seen[p.imageKey] = true, true
		if colors[p.item.name] == nil {
			colors[p.item.name] = map[string]bool{}
		}

		colors[p.item.name][p.color.name] = true
	}

	if len(products) != 1000 || soldOut < 40 || soldOut > 150 {
		t.Errorf("%d products, %d sold out", len(products), soldOut)
	}

	for item, found := range colors {
		if len(found) != len(demoColors) {
			t.Errorf("%s comes in %d colours", item, len(found))
		}
	}
}
