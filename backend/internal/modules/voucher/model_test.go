package voucher

import (
	"math/rand/v2"
	"slices"
	"testing"
)

func TestOff(t *testing.T) {
	for name, tt := range map[string]struct {
		terms          Terms
		eligible, want int64
	}{
		"percent rounds down":      {Terms{PercentOff: 10}, 1999, 199},
		"percent below the most":   {Terms{PercentOff: 10, MaxDiscount: new(int64(200))}, 1999, 199},
		"percent above the most":   {Terms{PercentOff: 10, MaxDiscount: new(int64(100))}, 1999, 100},
		"everything":               {Terms{PercentOff: 100}, 1999, 1999},
		"amount":                   {Terms{AmountOff: 500}, 1999, 500},
		"amount above the items":   {Terms{AmountOff: 5000}, 1999, 1999},
		"nothing left of too low":  {Terms{PercentOff: 1}, 99, 0},
		"more than fits in 64 bit": {Terms{PercentOff: 50}, 9e18, 45e17},
	} {
		if got := tt.terms.off(tt.eligible); got != tt.want {
			t.Errorf("%s: got %d, want %d", name, got, tt.want)
		}
	}
}

func TestSplit(t *testing.T) {
	for name, tt := range map[string]struct {
		total           int64
		subtotals, want []int64
	}{
		"one":                       {7, []int64{100}, []int64{7}},
		"even":                      {10, []int64{100, 100}, []int64{5, 5}},
		"leftover to the largest":   {100, []int64{100, 101, 100}, []int64{33, 34, 33}},
		"leftover to the first":     {10, []int64{100, 100, 100}, []int64{4, 3, 3}},
		"no more than the subtotal": {2, []int64{1, 1, 1}, []int64{1, 1, 0}},
		"free item":                 {10, []int64{0, 20}, []int64{0, 10}},
		"nothing":                   {0, []int64{0, 0}, []int64{0, 0}},
	} {
		if got := split(tt.total, tt.subtotals); !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %v, want %v", name, got, tt.want)
		}
	}
}

func TestSplitAddsUp(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for range 100_000 {
		highest := []int64{5, 1000, 1e12}[random.IntN(3)]
		subtotals := make([]int64, 1+random.IntN(6))
		var sum int64
		for i := range subtotals {
			subtotals[i] = random.Int64N(highest + 1)
			sum += subtotals[i]
		}

		total := random.Int64N(sum + 1)
		var got int64
		for i, share := range split(total, subtotals) {
			if share < 0 || share > subtotals[i] {
				t.Fatalf("%d of %v: share %d is %d", total, subtotals, i, share)
			}

			got += share
		}

		if got != total {
			t.Fatalf("%d of %v: the shares add up to %d", total, subtotals, got)
		}
	}
}
