//go:build integration

package main

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
)

const newPassword = "a-brand-new-password"

func (c *client) resetToken(lifetime string) string {
	c.t.Helper()
	token := uuid.NewString()
	_, err := c.pool.Exec(c.t.Context(), `
		INSERT INTO verification_tokens (user_id, purpose, token_hash, expires_at)
		SELECT id, 'reset_password', encode(sha256($2::text::bytea), 'hex'), now() + $3::text::interval
		FROM users WHERE email = $1`, c.email, token, lifetime)
	if err != nil {
		c.t.Fatal(err)
	}

	return token
}

func (c *client) reset(token, password string) *httptest.ResponseRecorder {
	return c.post("reset-password", "", `{"token":"`+token+`","password":"`+password+`"}`)
}

func TestForgotPassword(t *testing.T) {
	c := newClient(t)
	requests := func() (n int) {
		err := c.pool.QueryRow(t.Context(), `
			SELECT count(*) FROM outbox_events e JOIN users u ON e.payload->>'userId' = u.id::text
			WHERE u.email = $1 AND e.topic = 'user.password_reset_requested'`, c.email).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}

		return n
	}

	forgot := func(email string) {
		t.Helper()
		if w := c.post("forgot-password", "", `{"email":"`+email+`"}`); w.Code != 204 || w.Body.Len() != 0 {
			t.Errorf("%s: got %d %s", email, w.Code, w.Body)
		}
	}

	forgot(c.email)
	forgot("nobody-" + c.email)
	forgot("not-an-email")
	if n := requests(); n != 1 {
		t.Errorf("queued %d emails", n)
	}

	c.setStatus("suspended")
	forgot(c.email)
	if n := requests(); n != 1 {
		t.Error("queued an email for a suspended account")
	}
}

func TestResetPassword(t *testing.T) {
	c := newClient(t)
	phone, laptop := c.tokens(c.login(c.email, password)), c.tokens(c.login(c.email, password))
	token, otherLink := c.resetToken("30 minutes"), c.resetToken("30 minutes")

	c.expect(c.reset("nope", newPassword), 400, "INVALID_TOKEN")
	c.expect(c.reset(c.resetToken("-1 second"), newPassword), 400, "INVALID_TOKEN")
	c.expect(c.reset(token, "short"), 422, "VALIDATION_ERROR")
	c.tokens(c.login(c.email, password)) // nothing has changed yet

	c.newIP() // more tries than the rate limit allows
	c.expect(c.reset(token, newPassword), 204, "")
	c.expect(c.reset(token, newPassword), 400, "INVALID_TOKEN")
	c.expect(c.reset(otherLink, newPassword), 400, "INVALID_TOKEN")
	c.expect(c.refresh(phone.RefreshToken), 401, "UNAUTHORIZED")
	c.expect(c.post("logout", laptop.AccessToken, ""), 401, "UNAUTHORIZED")
	c.expect(c.login(c.email, password), 401, "INVALID_CREDENTIALS")
	c.tokens(c.login(c.email, newPassword))
}

// A login that checked the old password must not outlive a reset.
func TestLoginDuringPasswordChange(t *testing.T) {
	c, other := newClient(t), newClient(t)
	tx, err := c.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = tx.Rollback(t.Context()) }()

	if _, err := tx.Exec(t.Context(), `
		UPDATE users SET password_hash = (SELECT password_hash FROM users WHERE email = $2) WHERE email = $1`,
		c.email, other.email); err != nil {
		t.Fatal(err)
	}

	result := make(chan *httptest.ResponseRecorder)
	go func() { result <- c.login(c.email, password) }()
	select {
	case w := <-result:
		t.Fatalf("login did not wait: %d %s", w.Code, w.Body)
	case <-time.After(time.Second):
	}

	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	c.expect(<-result, 401, "INVALID_CREDENTIALS")
}
