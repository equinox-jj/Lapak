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

const (
	verifyEmailTTL   = 24 * time.Hour
	resetPasswordTTL = 30 * time.Minute
)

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

func newPasswordResetHandler(n *Notifier) outbox.Handler {
	return outbox.Handler{Topic: TopicPasswordResetRequested, Handle: n.sendPasswordReset}
}

func (n *Notifier) sendVerification(ctx context.Context, payload []byte) error {
	user, found, err := n.recipient(ctx, payload)
	if err != nil || !found || user.EmailVerified {
		return err
	}

	link, err := n.newLink(ctx, user, purposeVerifyEmail, verifyEmailTTL, "verify")
	if err != nil {
		return err
	}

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

func (n *Notifier) sendPasswordReset(ctx context.Context, payload []byte) error {
	user, found, err := n.recipient(ctx, payload)
	if err != nil || !found {
		return err
	}

	link, err := n.newLink(ctx, user, purposeResetPassword, resetPasswordTTL, "reset")
	if err != nil {
		return err
	}

	return n.mailer.Send(ctx, mailer.Message{
		To:      user.Email,
		Subject: "Reset your Lapak password",
		Text: fmt.Sprintf(`Hi %s,

Open this link to choose a new password:

%s

The link works for 30 minutes. Changing your password logs you out on every device.
If you did not ask for this, you can ignore this email. Your password stays the same.
`, user.FullName, link),
	})
}

// recipient reports false when the user should no longer get email.
func (n *Notifier) recipient(ctx context.Context, payload []byte) (User, bool, error) {
	var event UserEvent
	if err := json.Unmarshal(payload, &event); err != nil {
		return User{}, false, fmt.Errorf("decode event: %w", err)
	}

	return n.repo.ActiveUser(ctx, event.UserID)
}

// newLink creates a new token on every attempt, because only hashes are
// stored. Earlier links keep working until they expire.
func (n *Notifier) newLink(
	ctx context.Context,
	user User,
	purpose string,
	ttl time.Duration,
	path string,
) (string, error) {
	token, hash := newToken()
	if err := n.repo.InsertToken(ctx, user.ID, purpose, hash, time.Now().Add(ttl)); err != nil {
		return "", err
	}

	link := n.webURL.JoinPath(path)
	link.RawQuery = url.Values{"token": {token}}.Encode()
	return link.String(), nil
}
