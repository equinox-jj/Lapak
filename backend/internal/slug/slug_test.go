package slug

import "testing"

func TestMake(t *testing.T) {
	for name, want := range map[string]string{
		"Toko Budi":           "toko-budi",
		"  Café & Crème 24! ": "cafe-creme-24",
		"A--B__C":             "a-b-c",
		"東京":                  "",
	} {
		if got := Make(name); got != want {
			t.Errorf("%q: got %q, want %q", name, got, want)
		}
	}
}
