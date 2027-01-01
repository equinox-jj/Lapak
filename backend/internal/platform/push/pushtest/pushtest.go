// Package pushtest has a pretend Firebase for tests.
package pushtest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
)

// Tokens that start with these get the answers that Firebase gives. All others work.
const (
	Gone      = "gone-"      // the app was removed
	Malformed = "malformed-" // never was a token
	Foreign   = "foreign-"   // of another Firebase project
	Mistake   = "mistake-"   // something else in the message is wrong
	Down      = "down-"
)

var answers = map[string]struct {
	status int
	body   string
}{
	Gone: {404, `{"error":{"code":404,"message":"NotRegistered","status":"NOT_FOUND","details":[
		{"errorCode":"UNREGISTERED"}]}}`},
	Malformed: {400, `{"error":{"code":400,"message":"Not a valid token","status":"INVALID_ARGUMENT","details":[
		{"errorCode":"INVALID_ARGUMENT"},{"fieldViolations":[{"field":"message.token"}]}]}}`},
	Foreign: {403, `{"error":{"code":403,"message":"SenderId mismatch","status":"PERMISSION_DENIED","details":[
		{"errorCode":"SENDER_ID_MISMATCH"}]}}`},
	Mistake: {400, `{"error":{"code":400,"message":"Invalid data","status":"INVALID_ARGUMENT","details":[
		{"errorCode":"INVALID_ARGUMENT"},{"fieldViolations":[{"field":"message.data"}]}]}}`},
	Down: {503, `try later`},
}

type (
	// Firebase keeps what it was asked to send.
	Firebase struct {
		Config config.Config // for push.New

		mu     sync.Mutex
		sent   []Message
		logins int
	}

	Message struct {
		Token        string
		Notification struct{ Title, Body string }
		Data         map[string]string
		Android      struct{ TTL string }
		APNS         struct{ Headers map[string]string }
	}
)

func New(t *testing.T) *Firebase {
	t.Helper()
	f := &Firebase{}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}

	account, err := json.Marshal(map[string]string{
		"project_id":   "lapak-test",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": "push@lapak-test.example.com",
		"token_uri":    server.URL + "/token",
	})
	if err != nil {
		t.Fatal(err)
	}

	f.Config.FirebaseServiceAccount = base64.StdEncoding.EncodeToString(account)
	f.Config.FirebaseURL = server.URL
	return f
}

// Sent returns the messages that Firebase accepted.
func (f *Firebase) Sent() []Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Message{}, f.sent...)
}

// Logins returns how many access tokens it gave.
func (f *Firebase) Logins() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.logins
}

func (f *Firebase) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")

	if r.URL.Path == "/token" {
		f.logins++
		_, _ = w.Write([]byte(`{"access_token":"access","token_type":"Bearer","expires_in":3600}`))
		return
	}

	var req struct{ Message Message }
	if r.URL.Path != "/v1/projects/lapak-test/messages:send" || r.Header.Get("Authorization") != "Bearer access" ||
		json.NewDecoder(r.Body).Decode(&req) != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	for prefix, answer := range answers {
		if strings.HasPrefix(req.Message.Token, prefix) {
			w.WriteHeader(answer.status)
			_, _ = w.Write([]byte(answer.body))
			return
		}
	}

	f.sent = append(f.sent, req.Message)
	_, _ = w.Write([]byte(`{"name":"projects/lapak-test/messages/1"}`))
}
