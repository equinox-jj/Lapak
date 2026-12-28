//go:build integration

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

func TestRegister(t *testing.T) {
	var engine *gin.Engine
	var pool *pgxpool.Pool
	newAPI(t, &engine, &pool)
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/auth/register", strings.NewReader(body)))
		return w
	}
	email := "Budi-" + uuid.NewString() + "@example.com"
	body := func(email string) string {
		return `{"email":"` + email + `","password":"correct-horse-battery","fullName":"Budi Santoso"}`
	}

	w := post(body(email))
	if w.Code != 201 || w.Header().Get("Location") != "/v1/me" {
		t.Fatalf("got %d %v %s", w.Code, w.Header(), w.Body)
	}
	var res openapi.UserResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Data.Email != email || res.Data.FullName != "Budi Santoso" || res.Data.EmailVerified {
		t.Errorf("got %+v", res.Data)
	}

	var hash, role string
	var events int
	err := pool.QueryRow(t.Context(), `
		SELECT u.password_hash, r.code,
		       (SELECT count(*) FROM outbox_events
		        WHERE topic = 'user.registered' AND payload = jsonb_build_object('userId', u.id))
		FROM users u JOIN user_roles ur ON ur.user_id = u.id JOIN roles r ON r.id = ur.role_id
		WHERE u.id = $1`, res.Data.Id).Scan(&hash, &role, &events)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") || role != "customer" || events != 1 {
		t.Errorf("hash %q, role %q, events %d", hash, role, events)
	}

	if w := post(body(strings.ToUpper(email))); w.Code != 409 || !strings.Contains(w.Body.String(), `"code":"EMAIL_TAKEN"`) {
		t.Errorf("same email in another case: got %d %s", w.Code, w.Body)
	}
	if w := post(`{"email":"nope","password":"short","fullName":""}`); w.Code != 422 || strings.Count(w.Body.String(), `"field"`) != 3 {
		t.Errorf("invalid fields: got %d %s", w.Code, w.Body)
	}
	if w := post(`{"email":`); w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"BAD_REQUEST"`) {
		t.Errorf("malformed JSON: got %d %s", w.Code, w.Body)
	}
}
