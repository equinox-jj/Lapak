package cart

import (
	"strings"
	"testing"
)

func TestGuest(t *testing.T) {
	for token, want := range map[string]bool{
		"5b1f0e0c-7f4e-4f0e-9d2b-3c6a1e8f9a10": true,
		strings.Repeat("a", 32):                true,
		strings.Repeat("a", 128):               true,
		strings.Repeat("a", 31):                false,
		strings.Repeat("a", 129):               false,
		strings.Repeat("a", 32) + "\n":         false,
		strings.Repeat("é", 32):                false,
		"":                                     false,
	} {
		owner, ok := Guest(token)
		if ok != want {
			t.Errorf("%q: got %v, want %v", token, ok, want)
		}

		if token != "" && strings.Contains(*owner.guestHash, token) {
			t.Errorf("%q is not hashed", token)
		}
	}
}

func TestSubtotalFitsTheLargestCart(t *testing.T) {
	items := make([]Item, maxItems)
	for i := range items {
		items[i] = Item{Price: 1_000_000_000_000, Quantity: maxQuantity, IsSold: true}
	}

	if got := (StoreItems{Items: items}).Subtotal(); got != 100_000_000_000_000_000 {
		t.Errorf("got %d", got)
	}
}
