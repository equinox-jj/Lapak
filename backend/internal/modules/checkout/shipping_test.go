package checkout

import "testing"

func TestShippingOptions(t *testing.T) {
	for grams, want := range map[int64][2]int64{
		0:               {18_000, 32_000},
		1:               {18_000, 32_000},
		1000:            {18_000, 32_000},
		1001:            {26_000, 47_000},
		3000:            {34_000, 62_000},
		100_000_000_000: {800_000_010_000, 1_500_000_017_000}, // the heaviest cart
	} {
		options := shippingOptions(grams)
		if len(options) != 2 || options[0].Service != "regular" || options[0].Fee != want[0] ||
			options[1].Service != "express" || options[1].Fee != want[1] {
			t.Errorf("%d g: got %+v, want %v", grams, options, want)
		}
	}
}
