// Package push sends notifications to phones with Firebase Cloud Messaging.
package push

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	gojwt "github.com/golang-jwt/jwt/v5"
	"go.uber.org/fx"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
)

const (
	timeout = 8 * time.Second // signing in and sending both fit in one outbox attempt
	scope   = "https://www.googleapis.com/auth/firebase.messaging"

	// ttl is how long Firebase keeps a message for a phone that is off.
	ttl = 24 * time.Hour

	maxAnswer = 1 << 20 // bytes
)

// ErrUnknownToken means that the phone can never be reached with this token, for
// example because the app was removed.
var ErrUnknownToken = errors.New("firebase does not know this token")

var Module = fx.Module("push", fx.Provide(New))

type (
	Sender struct {
		client *http.Client // nil when push is off
		url    string
	}

	Message struct {
		Token string
		Title string
		Body  string
		Data  map[string]string // for the app, to open the right screen
	}

	// serviceAccount is the key file that Firebase gives.
	serviceAccount struct {
		ProjectID    string `json:"project_id"`
		PrivateKeyID string `json:"private_key_id"`
		PrivateKey   string `json:"private_key"`
		ClientEmail  string `json:"client_email"`
		TokenURI     string `json:"token_uri"`
	}

	request struct {
		Message message `json:"message"`
	}

	message struct {
		Token        string            `json:"token"`
		Notification notification      `json:"notification"`
		Data         map[string]string `json:"data,omitempty"`
		Android      android           `json:"android"`
		APNS         apns              `json:"apns"`
	}

	notification struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}

	android struct {
		TTL string `json:"ttl"`
	}

	apns struct {
		Headers map[string]string `json:"headers"`
	}

	failure struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
			Details []struct {
				ErrorCode       string `json:"errorCode"`
				FieldViolations []struct {
					Field string `json:"field"`
				} `json:"fieldViolations"`
			} `json:"details"`
		} `json:"error"`
	}
)

// New returns a Sender that is off when there is no service account.
func New(cfg config.Config) (*Sender, error) {
	if cfg.FirebaseServiceAccount == "" {
		return &Sender{}, nil
	}

	// The errors do not show the value, which is secret.
	data, err := base64.StdEncoding.DecodeString(cfg.FirebaseServiceAccount)
	if err != nil {
		return nil, errors.New("FIREBASE_SERVICE_ACCOUNT must be the key file in base64")
	}

	var account serviceAccount
	if err := json.Unmarshal(data, &account); err != nil {
		return nil, errors.New("FIREBASE_SERVICE_ACCOUNT does not contain JSON")
	}

	_, err = gojwt.ParseRSAPrivateKeyFromPEM([]byte(account.PrivateKey))
	if err != nil || account.ProjectID == "" || account.ClientEmail == "" || account.TokenURI == "" {
		return nil, errors.New("FIREBASE_SERVICE_ACCOUNT is not the key of a service account")
	}

	auth := jwt.Config{
		Email:        account.ClientEmail,
		PrivateKey:   []byte(account.PrivateKey),
		PrivateKeyID: account.PrivateKeyID,
		Scopes:       []string{scope},
		TokenURL:     account.TokenURI,
	}

	// This client is for signing in. The one it makes reuses the access token.
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Timeout: timeout})
	client := auth.Client(ctx)
	client.Timeout = 2 * timeout

	return &Sender{
		client: client,
		url: strings.TrimSuffix(cfg.FirebaseURL, "/") + "/v1/projects/" +
			url.PathEscape(account.ProjectID) + "/messages:send",
	}, nil
}

// Enabled reports whether there is a service account to send with.
func (s *Sender) Enabled() bool { return s.client != nil }

// Send returns ErrUnknownToken when the token should be forgotten.
func (s *Sender) Send(ctx context.Context, m Message) error {
	body, err := json.Marshal(request{Message: message{
		Token:        m.Token,
		Notification: notification{Title: m.Title, Body: m.Body},
		Data:         m.Data,
		Android:      android{TTL: strconv.Itoa(int(ttl.Seconds())) + "s"},
		APNS: apns{Headers: map[string]string{
			"apns-expiration": strconv.FormatInt(time.Now().Add(ttl).Unix(), 10),
		}},
	}})
	if err != nil {
		return fmt.Errorf("encode push: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create push request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	res, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("send push: %w", err)
	}

	defer func() { _ = res.Body.Close() }()

	answer, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return fmt.Errorf("read push answer: %w", err)
	}

	if res.StatusCode == http.StatusOK {
		return nil
	}

	var f failure
	_ = json.Unmarshal(answer, &f) // a proxy can answer with something else
	if f.isUnknownToken() {
		return ErrUnknownToken
	}

	return fmt.Errorf("send push: firebase answered %d %s: %s", res.StatusCode, f.Error.Status, f.Error.Message)
}

// isUnknownToken is not for every INVALID_ARGUMENT, because a mistake in the
// message must not make us forget phones.
func (f failure) isUnknownToken() bool {
	for _, d := range f.Error.Details {
		if d.ErrorCode == "UNREGISTERED" || d.ErrorCode == "SENDER_ID_MISMATCH" {
			return true
		}

		for _, v := range d.FieldViolations {
			if v.Field == "message.token" {
				return true
			}
		}
	}

	return false
}
