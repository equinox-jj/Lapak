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

func TestValid(t *testing.T) {
	for s, want := range map[string]bool{
		"toko-budi-24": true,
		"":             false,
		"Toko":         false,
		"a b":          false,
		"café":         false,
		"a\x00":        false,
		"\xff":         false,
	} {
		if got := Valid(s); got != want {
			t.Errorf("%q: got %v, want %v", s, got, want)
		}
	}
}
