//go:build integration

package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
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

func TestSendsAccountEmails(t *testing.T) {
	var pool *pgxpool.Pool
	app := fxtest.New(t, options(), fx.Populate(&pool))
	app.RequireStart()
	t.Cleanup(func() { app.RequireStop() })

	for _, tt := range []struct {
		topic, path, purpose string
		minutes              float64
	}{
		{"user.registered", "verify", "verify_email", 24 * 60},
		{"user.password_reset_requested", "reset", "reset_password", 30},
	} {
		t.Run(tt.topic, func(t *testing.T) {
			email := uuid.NewString() + "@example.com"
			_, err := pool.Exec(t.Context(), `
				WITH u AS (INSERT INTO users (email, full_name) VALUES ($1, 'Siti Nurhalizá') RETURNING id)
				INSERT INTO outbox_events (topic, payload)
				SELECT $2, jsonb_build_object('userId', id) FROM u`, email, tt.topic)
			if err != nil {
				t.Fatal(err)
			}

			text := waitForEmail(t, email)
			if !strings.HasPrefix(text, "Hi Siti Nurhalizá,") {
				t.Errorf("email text: %s", text)
			}

			link := regexp.MustCompile(`http://\S+/` + tt.path + `\?token=([\w-]{43})\s`).FindStringSubmatch(text)
			if link == nil {
				t.Fatalf("no link in: %s", text)
			}

			var minutes float64
			err = pool.QueryRow(t.Context(), `
				SELECT round(extract(epoch FROM expires_at - now()) / 60)
				FROM verification_tokens t JOIN users u ON u.id = t.user_id
				WHERE u.email = $1 AND purpose = $2 AND token_hash = encode(sha256($3::text::bytea), 'hex')`,
				email, tt.purpose, link[1]).Scan(&minutes)
			if err != nil || minutes != tt.minutes {
				t.Errorf("token lasts %v minutes, %v", minutes, err)
			}
		})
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

func TestRunsJobs(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}

	defer pool.Close()

	var checkoutID, userID string
	err = pool.QueryRow(t.Context(), `
		WITH u AS (
			INSERT INTO users (email, full_name) VALUES (gen_random_uuid() || '@example.com', 'Budi') RETURNING id
		), k AS (
			INSERT INTO idempotency_keys (user_id, key, request_hash, created_at)
			SELECT id, unnest(ARRAY['old', 'new']), '', unnest(ARRAY[now() - interval '25 hours', now()]) FROM u
		)
		INSERT INTO checkouts (user_id, total, expires_at) SELECT id, 0, now() FROM u RETURNING id, user_id`).
		Scan(&checkoutID, &userID)
	if err != nil {
		t.Fatal(err)
	}

	app := fxtest.New(t, options())
	app.RequireStart()
	t.Cleanup(func() { app.RequireStop() })

	var status, keys string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		err := pool.QueryRow(t.Context(), `SELECT status,
			(SELECT string_agg(key, ' ') FROM idempotency_keys WHERE user_id = $2::uuid)
			FROM checkouts WHERE id = $1::uuid`, checkoutID, userID).Scan(&status, &keys)
		if err != nil {
			t.Fatal(err)
		}

		if status == "expired" && keys == "new" {
			return
		}
	}

	t.Errorf("checkout is %s, keys are %q", status, keys)
}
