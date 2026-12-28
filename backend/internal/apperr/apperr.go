// Package apperr holds the error type services return. It knows nothing about
// HTTP; httpx decides the status for each code.
package apperr

import "time"

type (
	// Error is a failure the client may see. Declare one per case in a module's
	// model.go, for example:
	//
	//	var ErrInsufficientStock = apperr.New("INSUFFICIENT_STOCK", "Not enough stock.")
	Error struct {
		Code   string
		Detail string
		Fields []Field

		// RetryAfter says how long to wait before trying again, if that helps.
		RetryAfter time.Duration
	}

	// Field is one invalid input.
	Field struct {
		Name, Code, Message string
	}
)

func New(code, detail string) *Error { return &Error{Code: code, Detail: detail} }

// Validation reports every invalid field at once.
func Validation(fields ...Field) *Error {
	return &Error{Code: "VALIDATION_ERROR", Fields: fields}
}

func (e *Error) Error() string { return e.Code + ": " + e.Detail }
