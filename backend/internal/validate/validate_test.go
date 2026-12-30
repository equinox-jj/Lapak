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
	multiline := func(value string) func(*Fields) {
		return func(f *Fields) { f.OptionalMultilineText("x", value, 5) }
	}
	email := func(value string) func(*Fields) { return func(f *Fields) { f.Email("x", value) } }
	phone := func(value string) func(*Fields) { return func(f *Fields) { f.OptionalPhone("x", value) } }
	link := func(value string) func(*Fields) { return func(f *Fields) { f.OptionalURL("x", value, 30) } }

	tests := map[string]struct {
		check func(*Fields)
		want  string // empty when valid
	}{
		"text":                 {text("abcde"), ""},
		"text counts runes":    {text("ééééé"), ""},
		"text empty":           {text(""), "REQUIRED"},
		"text too long":        {text("abcdef"), "TOO_LONG"},
		"text with NUL":        {text("a\x00"), "INVALID_FORMAT"},
		"text not UTF-8":       {text("a\xff"), "INVALID_FORMAT"},
		"text with line break": {text("a\nb"), "INVALID_FORMAT"},
		"optional empty":       {optional(""), ""},
		"optional too long":    {optional("abcdef"), "TOO_LONG"},
		"multiline":            {multiline("a\r\n\tb"), ""},
		"multiline too long":   {multiline("abcdef"), "TOO_LONG"},
		"multiline with NUL":   {multiline("a\x00"), "INVALID_FORMAT"},
		"required multiline":   {func(f *Fields) { f.MultilineText("x", "", 5) }, "REQUIRED"},
		"email":                {email("budi@example.com"), ""},
		"email empty":          {email(""), "REQUIRED"},
		"email without domain": {email("budi"), "INVALID_FORMAT"},
		"email with name":      {email("Budi <budi@example.com>"), "INVALID_FORMAT"},
		"email too long":       {email(strings.Repeat("a", 250) + "@b.co"), "TOO_LONG"},
		"phone":                {phone("+6281234567890"), ""},
		"phone empty":          {phone(""), ""},
		"required phone empty": {func(f *Fields) { f.Phone("x", "") }, "REQUIRED"},
		"required phone wrong": {func(f *Fields) { f.Phone("x", "0812") }, "INVALID_FORMAT"},
		"phone too short":      {phone("0812345"), "INVALID_FORMAT"},
		"phone with letters":   {phone("0812345678x"), "INVALID_FORMAT"},
		"URL":                  {link("https://example.com/a.png"), ""},
		"URL empty":            {link(""), ""},
		"URL too long":         {link("https://example.com/" + strings.Repeat("a", 30)), "TOO_LONG"},
		"URL with script":      {link("javascript:alert(1)"), "INVALID_FORMAT"},
		"URL without host":     {link("https:///a.png"), "INVALID_FORMAT"},
		"URL with credentials": {link("https://a:b@example.com"), "INVALID_FORMAT"},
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

func TestPageLimit(t *testing.T) {
	for limit, valid := range map[int]bool{0: false, 1: true, 100: true, 101: false} {
		var f Fields
		if got := f.PageLimit(&limit); got != limit || (f.Err() == nil) != valid {
			t.Errorf("%d: got %d, %v", limit, got, f.Err())
		}
	}

	var f Fields
	if got := f.PageLimit(nil); got != 20 || f.Err() != nil {
		t.Errorf("default: got %d, %v", got, f.Err())
	}
}
