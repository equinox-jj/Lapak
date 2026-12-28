// Package mailer sends plain text email over SMTP.
package mailer

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"time"

	"github.com/google/uuid"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
)

const timeout = 10 * time.Second

var Module = fx.Module("mailer", fx.Provide(New))

type (
	Mailer struct {
		host, addr string
		auth       smtp.Auth
		from       *mail.Address
	}

	Message struct {
		To      string
		Subject string
		Text    string
	}
)

func New(cfg config.Config) (*Mailer, error) {
	u, err := url.Parse(cfg.SMTPURL)
	if err != nil || u.Scheme != "smtp" || u.Hostname() == "" || u.Port() == "" {
		// Without the value, which may hold a password.
		return nil, errors.New("SMTP_URL must look like smtp://user:password@host:port")
	}

	from, err := mail.ParseAddress(cfg.MailFrom)
	if err != nil {
		return nil, fmt.Errorf("MAIL_FROM: %w", err)
	}

	m := &Mailer{host: u.Hostname(), addr: u.Host, from: from}
	if u.User != nil {
		password, _ := u.User.Password()
		m.auth = smtp.PlainAuth("", u.User.Username(), password, m.host) // refuses to run without TLS
	}

	return m, nil
}

func (m *Mailer) Send(ctx context.Context, msg Message) error {
	to, err := mail.ParseAddress(msg.To)
	if err != nil {
		return errors.New("send email: the recipient address is not valid")
	}

	if err := m.send(ctx, to, msg); err != nil {
		// A server's reply can repeat the recipient, so keep only its code.
		if reply, ok := errors.AsType[*textproto.Error](err); ok {
			return fmt.Errorf("send email: server replied %d", reply.Code)
		}

		return fmt.Errorf("send email: %w", err)
	}

	return nil
}

func (m *Mailer) send(ctx context.Context, to *mail.Address, msg Message) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	conn, err := new(net.Dialer).DialContext(ctx, "tcp", m.addr)
	if err != nil {
		return err
	}

	defer func() { _ = conn.Close() }()

	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return err
		}
	}

	c, err := smtp.NewClient(conn, m.host)
	if err != nil {
		return err
	}

	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(&tls.Config{ServerName: m.host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	}

	if m.auth != nil {
		if err := c.Auth(m.auth); err != nil {
			return err
		}
	}

	if err := c.Mail(m.from.Address); err != nil {
		return err
	}

	if err := c.Rcpt(to.Address); err != nil {
		return err
	}

	w, err := c.Data()
	if err != nil {
		return err
	}

	if _, err := w.Write(m.encode(to, msg)); err != nil {
		return err
	}

	if err := w.Close(); err != nil {
		return err
	}

	_ = c.Quit() // the server has already accepted the message
	return nil
}

// encode uses base64 for the body, so its text needs no further escaping.
func (m *Mailer) encode(to *mail.Address, msg Message) []byte {
	var b bytes.Buffer
	for _, h := range [][2]string{
		{"From", m.from.String()},
		{"To", to.String()},
		{"Subject", mime.QEncoding.Encode("utf-8", msg.Subject)},
		{"Date", time.Now().Format(time.RFC1123Z)},
		{"Message-ID", "<" + uuid.NewString() + "@" + m.host + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "base64"},
	} {
		fmt.Fprintf(&b, "%s: %s\r\n", h[0], h[1])
	}

	b.WriteString("\r\n")

	body := base64.StdEncoding.EncodeToString([]byte(msg.Text))
	for len(body) > 76 {
		b.WriteString(body[:76] + "\r\n")
		body = body[76:]
	}

	b.WriteString(body + "\r\n")
	return b.Bytes()
}
