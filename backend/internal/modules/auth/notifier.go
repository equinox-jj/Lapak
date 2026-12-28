package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/mailer"
	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
)

const verifyEmailTTL = 24 * time.Hour

// Notifier sends account emails from the worker.
type Notifier struct {
	repo   *Repository
	mailer *mailer.Mailer
	webURL *url.URL
}

func NewNotifier(repo *Repository, m *mailer.Mailer, cfg config.Config) (*Notifier, error) {
	u, err := url.Parse(cfg.WebURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("WEB_URL must be a full URL, got %q", cfg.WebURL)
	}
	return &Notifier{repo: repo, mailer: m, webURL: u}, nil
}

func newUserRegisteredHandler(n *Notifier) outbox.Handler {
	return outbox.Handler{Topic: TopicUserRegistered, Handle: n.sendVerification}
}

// sendVerification creates a new token on every attempt, because only hashes
// are stored. Earlier links keep working until they expire.
func (n *Notifier) sendVerification(ctx context.Context, payload []byte) error {
	var event UserRegistered
	if err := json.Unmarshal(payload, &event); err != nil {
		return fmt.Errorf("decode event: %w", err)
	}
	user, found, err := n.repo.ActiveUser(ctx, event.UserID)
	if err != nil {
		return err
	}
	if !found || user.EmailVerified {
		return nil
	}
	token, hash := newToken()
	if err := n.repo.InsertToken(ctx, user.ID, purposeVerifyEmail, hash, time.Now().Add(verifyEmailTTL)); err != nil {
		return err
	}
	link := n.webURL.JoinPath("verify")
	link.RawQuery = url.Values{"token": {token}}.Encode()
	return n.mailer.Send(ctx, mailer.Message{
		To:      user.Email,
		Subject: "Verify your email for Lapak",
		Text: fmt.Sprintf(`Hi %s,

Open this link to verify your email address:

%s

The link works for 24 hours. If you did not create a Lapak account, you can ignore this email.
`, user.FullName, link),
	})
}
