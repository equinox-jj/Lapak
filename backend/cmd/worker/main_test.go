//go:build integration

package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
)

const mailAPI = "http://localhost:8026/api/v1" // the mail service in docker-compose.yml

func TestSendsVerificationEmail(t *testing.T) {
	var pool *pgxpool.Pool
	app := fxtest.New(t, options(), fx.Populate(&pool))
	app.RequireStart()
	t.Cleanup(func() { app.RequireStop() })

	email := uuid.NewString() + "@example.com"
	_, err := pool.Exec(t.Context(), `
		WITH u AS (INSERT INTO users (email, full_name) VALUES ($1, 'Siti Nurhalizá') RETURNING id)
		INSERT INTO outbox_events (topic, payload)
		SELECT 'user.registered', jsonb_build_object('userId', id) FROM u`, email)
	if err != nil {
		t.Fatal(err)
	}

	text := waitForEmail(t, email)
	if !strings.HasPrefix(text, "Hi Siti Nurhalizá,") {
		t.Errorf("email text: %s", text)
	}
	link := regexp.MustCompile(`http://\S+/verify\?token=([\w-]{43})\s`).FindStringSubmatch(text)
	if link == nil {
		t.Fatalf("no link in: %s", text)
	}
	var hours float64
	err = pool.QueryRow(t.Context(), `
		SELECT round(extract(epoch FROM expires_at - now()) / 3600)
		FROM verification_tokens t JOIN users u ON u.id = t.user_id
		WHERE u.email = $1 AND purpose = 'verify_email' AND token_hash = encode(sha256($2::text::bytea), 'hex')`,
		email, link[1]).Scan(&hours)
	if err != nil || hours != 24 {
		t.Errorf("token lasts %v hours, %v", hours, err)
	}
}

func waitForEmail(t *testing.T, to string) string {
	t.Helper()
	var found struct{ Messages []struct{ ID string } }
	for deadline := time.Now().Add(10 * time.Second); len(found.Messages) == 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no email arrived")
		}
		getJSON(t, mailAPI+"/search?query="+url.QueryEscape("to:"+to), &found)
	}
	var message struct{ Text string }
	getJSON(t, mailAPI+"/message/"+found.Messages[0].ID, &message)
	return strings.ReplaceAll(message.Text, "\r\n", "\n")
}

func getJSON(t *testing.T, url string, v any) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}
