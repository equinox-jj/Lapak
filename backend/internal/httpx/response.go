package httpx

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

type (
	Response[T any] struct {
		Data       T           `json:"data"`
		Pagination *Pagination `json:"pagination,omitempty"`
	}

	Pagination struct {
		Limit      int    `json:"limit"`
		NextCursor string `json:"nextCursor,omitempty"`
		HasMore    bool   `json:"hasMore"`
	}

	FieldError struct {
		Field   string `json:"field"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}

	// Problem follows RFC 9457.
	Problem struct {
		Type     string       `json:"type"`
		Title    string       `json:"title"`
		Status   int          `json:"status"`
		Detail   string       `json:"detail,omitempty"`
		Instance string       `json:"instance,omitempty"`
		Code     string       `json:"code"`
		TraceID  string       `json:"traceId,omitempty"`
		Errors   []FieldError `json:"errors,omitempty"`
	}
)

// JSON writes a success response.
func JSON(w http.ResponseWriter, status int, v any) {
	write(w, "application/json", status, v)
}

// Error writes a problem details response.
func Error(w http.ResponseWriter, p Problem) {
	write(w, "application/problem+json", p.Status, p)
}

func write(w http.ResponseWriter, contentType string, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		slog.Error("encode response", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		slog.Warn("write response", "error", err)
	}
}

// List writes a paginated success response. A nil slice is sent as [], not null.
func List[T any](w http.ResponseWriter, items []T, p Pagination) {
	if items == nil {
		items = []T{}
	}

	JSON(w, http.StatusOK, Response[[]T]{Data: items, Pagination: &p})
}
