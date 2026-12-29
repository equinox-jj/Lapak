package review

import "testing"

func TestPublicName(t *testing.T) {
	for full, want := range map[string]string{
		"Budi Agus Santoso": "Budi S.",
		" Siti  Élan ":      "Siti É.",
		"Suharto":           "Suharto",
		"":                  "",
	} {
		if got := publicName(full); got != want {
			t.Errorf("publicName(%q) = %q, want %q", full, got, want)
		}
	}
}
