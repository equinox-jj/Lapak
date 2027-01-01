package push_test

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/push"
	"github.com/equinox-jj/Lapak/backend/internal/platform/push/pushtest"
)

func TestSend(t *testing.T) {
	firebase := pushtest.New(t)
	sender, err := push.New(firebase.Config)
	if err != nil || !sender.Enabled() {
		t.Fatalf("enabled is %t, %v", sender.Enabled(), err)
	}

	m := push.Message{Token: "phone", Title: "Lapak", Body: "Shipped.", Data: map[string]string{"orderId": "1"}}
	for range 2 {
		if err := sender.Send(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}

	sent := firebase.Sent()
	if len(sent) != 2 || firebase.Logins() != 1 {
		t.Fatalf("%d messages, %d logins", len(sent), firebase.Logins())
	}

	if got := sent[0]; got.Token != "phone" || got.Notification.Title != "Lapak" ||
		got.Notification.Body != "Shipped." || got.Data["orderId"] != "1" || got.Android.TTL != "86400s" ||
		got.APNS.Headers["apns-expiration"] == "" {
		t.Errorf("got %+v", got)
	}

	for prefix, unknown := range map[string]bool{
		pushtest.Gone:      true,
		pushtest.Malformed: true,
		pushtest.Foreign:   true,
		pushtest.Mistake:   false,
		pushtest.Down:      false,
	} {
		m.Token = prefix + "secret"
		err := sender.Send(t.Context(), m)
		if err == nil || errors.Is(err, push.ErrUnknownToken) != unknown || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: got %v", prefix, err)
		}
	}
}

func TestNew(t *testing.T) {
	if sender, err := push.New(config.Config{}); err != nil || sender.Enabled() {
		t.Errorf("push without an account: %v", err)
	}

	encode := base64.StdEncoding.EncodeToString
	for _, account := range []string{
		"{}",
		encode([]byte("secret")),
		encode([]byte("{}")),
		encode([]byte(`{"project_id":"a","client_email":"b","token_uri":"c","private_key":"secret"}`)),
	} {
		_, err := push.New(config.Config{FirebaseServiceAccount: account})
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: got %v", account, err)
		}
	}
}
