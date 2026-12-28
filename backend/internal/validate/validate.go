// Package validate holds the input checks that modules share. Limits and rules
// about what a value means stay in the module that owns them.
package validate

import (
	"net/mail"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

const maxEmailLen = 254

// Fields collects every invalid field of a request. The zero value is ready to
// use. Trim values before checking them.
type Fields struct {
	invalid []apperr.Field
}

// Add records problems found by a module's own rules.
func (f *Fields) Add(problems ...apperr.Field) { f.invalid = append(f.invalid, problems...) }

// Err returns a VALIDATION_ERROR, or nil when every field is valid.
func (f *Fields) Err() error {
	if len(f.invalid) == 0 {
		return nil
	}
	return apperr.Validation(f.invalid...)
}

// Text checks a required single line of text. The length counts characters.
func (f *Fields) Text(name, value string, maxLen int) {
	if value == "" {
		f.required(name)
		return
	}
	f.OptionalText(name, value, maxLen)
}

// OptionalText is Text, but allows an empty value.
func (f *Fields) OptionalText(name, value string, maxLen int) {
	switch {
	case utf8.RuneCountInString(value) > maxLen:
		f.tooLong(name, maxLen)
	case strings.ContainsFunc(value, unicode.IsControl): // PostgreSQL refuses \x00
		f.Add(apperr.Field{Name: name, Code: "INVALID_FORMAT", Message: "Must not contain line breaks or control characters."})
	}
}

// Email checks a required email address.
func (f *Fields) Email(name, value string) {
	switch {
	case value == "":
		f.required(name)
	case len(value) > maxEmailLen:
		f.tooLong(name, maxEmailLen)
	case !IsEmail(value):
		f.Add(apperr.Field{Name: name, Code: "INVALID_FORMAT", Message: "Must be a valid email address."})
	}
}

// IsEmail refuses forms with a display name, such as "Name <a@b.c>".
func IsEmail(s string) bool {
	addr, err := mail.ParseAddress(s)
	return err == nil && addr.Address == s
}

func (f *Fields) required(name string) {
	f.Add(apperr.Field{Name: name, Code: "REQUIRED", Message: "This field is required."})
}

func (f *Fields) tooLong(name string, maxLen int) {
	f.Add(apperr.Field{Name: name, Code: "TOO_LONG", Message: "Must be at most " + strconv.Itoa(maxLen) + " characters."})
}
