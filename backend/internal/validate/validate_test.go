package validate

import (
	"errors"
	"strings"
	"testing"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

func TestFields(t *testing.T) {
	text := func(value string) func(*Fields) { return func(f *Fields) { f.Text("x", value, 5) } }
	optional := func(value string) func(*Fields) { return func(f *Fields) { f.OptionalText("x", value, 5) } }
	email := func(value string) func(*Fields) { return func(f *Fields) { f.Email("x", value) } }
	tests := map[string]struct {
		check func(*Fields)
		want  string // empty when valid
	}{
		"text":                 {text("abcde"), ""},
		"text counts runes":    {text("ééééé"), ""},
		"text empty":           {text(""), "REQUIRED"},
		"text too long":        {text("abcdef"), "TOO_LONG"},
		"text with NUL":        {text("a\x00"), "INVALID_FORMAT"},
		"text with line break": {text("a\nb"), "INVALID_FORMAT"},
		"optional empty":       {optional(""), ""},
		"optional too long":    {optional("abcdef"), "TOO_LONG"},
		"email":                {email("budi@example.com"), ""},
		"email empty":          {email(""), "REQUIRED"},
		"email without domain": {email("budi"), "INVALID_FORMAT"},
		"email with name":      {email("Budi <budi@example.com>"), "INVALID_FORMAT"},
		"email too long":       {email(strings.Repeat("a", 250) + "@b.co"), "TOO_LONG"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var f Fields
			tt.check(&f)
			err := f.Err()
			if tt.want == "" {
				if err != nil {
					t.Errorf("got %v", err)
				}
				return
			}
			var e *apperr.Error
			if !errors.As(err, &e) || e.Code != "VALIDATION_ERROR" || len(e.Fields) != 1 ||
				e.Fields[0].Name != "x" || e.Fields[0].Code != tt.want || e.Fields[0].Message == "" {
				t.Errorf("got %+v, want %s", err, tt.want)
			}
		})
	}
}

func TestFieldsReportsEveryProblem(t *testing.T) {
	var f Fields
	f.Text("a", "", 5)
	f.Add(apperr.Field{Name: "b", Code: "CUSTOM"})
	f.Email("c", "nope")
	var e *apperr.Error
	if !errors.As(f.Err(), &e) || len(e.Fields) != 3 {
		t.Errorf("got %+v", f.Err())
	}
}
