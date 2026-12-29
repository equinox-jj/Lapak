// Package validate holds the input checks that modules share. Limits and rules
// about what a value means stay in the module that owns them.
package validate

import (
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

const (
	maxEmailLen = 254

	defaultPageLimit = 20
	maxPageLimit     = 100
)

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
	case !utf8.ValidString(value), strings.ContainsFunc(value, unicode.IsControl): // PostgreSQL refuses \x00
		f.invalidFormat(name, "Must not contain line breaks or control characters.")
	}
}

// MultilineText is Text, but allows line breaks and tabs.
func (f *Fields) MultilineText(name, value string, maxLen int) {
	if value == "" {
		f.required(name)
		return
	}

	f.OptionalMultilineText(name, value, maxLen)
}

// OptionalMultilineText is OptionalText, but allows line breaks and tabs.
func (f *Fields) OptionalMultilineText(name, value string, maxLen int) {
	control := func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }
	switch {
	case utf8.RuneCountInString(value) > maxLen:
		f.tooLong(name, maxLen)
	case strings.ContainsFunc(value, control):
		f.invalidFormat(name, "Must not contain control characters.")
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
		f.invalidFormat(name, "Must be a valid email address.")
	}
}

var phonePattern = regexp.MustCompile(`^\+?[0-9]{8,15}$`)

// Phone checks a required phone number without spaces or dashes.
func (f *Fields) Phone(name, value string) {
	if value == "" {
		f.required(name)
		return
	}

	f.OptionalPhone(name, value)
}

// OptionalPhone is Phone, but allows an empty value.
func (f *Fields) OptionalPhone(name, value string) {
	if value != "" && !phonePattern.MatchString(value) {
		f.invalidFormat(name, "Must be a phone number with 8 to 15 digits.")
	}
}

// OptionalURL checks an https URL. It may be empty.
func (f *Fields) OptionalURL(name, value string, maxLen int) {
	if value == "" {
		return
	}
	if utf8.RuneCountInString(value) > maxLen {
		f.tooLong(name, maxLen)
		return
	}
	if u, err := url.Parse(value); err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		f.invalidFormat(name, "Must be a web address that starts with https://.")
	}
}

// PageLimit returns the limit of a list, or the default when it was left out.
func (f *Fields) PageLimit(limit *int) int {
	switch {
	case limit == nil:
		return defaultPageLimit
	case *limit < 1 || *limit > maxPageLimit:
		f.Add(apperr.Field{
			Name:    "limit",
			Code:    "OUT_OF_RANGE",
			Message: "Must be from 1 to " + strconv.Itoa(maxPageLimit) + ".",
		})
	}

	return *limit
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
	f.Add(apperr.Field{
		Name:    name,
		Code:    "TOO_LONG",
		Message: "Must be at most " + strconv.Itoa(maxLen) + " characters.",
	})
}

func (f *Fields) invalidFormat(name, message string) {
	f.Add(apperr.Field{Name: name, Code: "INVALID_FORMAT", Message: message})
}
