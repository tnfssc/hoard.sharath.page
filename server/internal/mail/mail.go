// Package mail sends hoard's transactional email (password reset, invitations)
// over SMTP with the standard library. Mail is optional: a Sender built from
// a disabled config refuses every message with ErrDisabled.
//
// Transport: smtps:// uses implicit TLS. smtp:// upgrades with STARTTLS and
// refuses to continue without it unless the host is loopback (a local relay
// such as Mailpit). AUTH only ever runs over TLS or loopback, which net/smtp
// enforces itself.
package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/config"
)

// ErrDisabled is returned when SMTP_URL is not set.
var ErrDisabled = errors.New("mail is not configured")

// sendTimeout bounds one whole conversation with the SMTP server.
const sendTimeout = 30 * time.Second

// Message is one plain-text email.
type Message struct {
	To      string
	Subject string
	Body    string
}

// Sender delivers Messages through the configured SMTP server.
type Sender struct {
	cfg config.Mail
	// tlsConfig is used for certificate checks; tests may replace it.
	tlsConfig func(host string) *tls.Config
}

// New returns a sender for cfg. It is safe to call with a disabled config.
func New(cfg config.Mail) *Sender {
	return &Sender{cfg: cfg, tlsConfig: func(host string) *tls.Config {
		return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	}}
}

// Enabled reports whether Send can deliver anything.
func (s *Sender) Enabled() bool { return s.cfg.Enabled() }

// Send delivers msg. It never logs the body: bodies carry reset links.
func (s *Sender) Send(ctx context.Context, msg Message) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()

	host := s.cfg.URL.Hostname()
	addr := s.cfg.URL.Host
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("smtp dial: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if s.cfg.URL.Scheme == "smtps" {
		tc := tls.Client(conn, s.tlsConfig(host))
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return fmt.Errorf("smtp tls: %w", err)
		}
		conn = tc
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("smtp greeting: %w", err)
	}
	defer c.Close()

	if err := s.upgrade(c, host); err != nil {
		return err
	}
	if u := s.cfg.URL.User; u != nil {
		pass, _ := u.Password()
		if err := c.Auth(smtp.PlainAuth("", u.Username(), pass, host)); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := c.Mail(s.cfg.From.Address); err != nil {
		return fmt.Errorf("smtp MAIL FROM: %w", err)
	}
	if err := c.Rcpt(msg.To); err != nil {
		return fmt.Errorf("smtp RCPT TO: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp DATA: %w", err)
	}
	if _, err := w.Write(s.render(msg)); err != nil {
		w.Close()
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp end data: %w", err)
	}
	return c.Quit()
}

// upgrade starts TLS on a plain smtp:// connection. Loopback relays may stay
// plain; anything else must offer STARTTLS.
func (s *Sender) upgrade(c *smtp.Client, host string) error {
	if s.cfg.URL.Scheme == "smtps" {
		return nil
	}
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(s.tlsConfig(host)); err != nil {
			return fmt.Errorf("smtp STARTTLS: %w", err)
		}
		return nil
	}
	if !isLoopback(host) {
		return errors.New("smtp server does not offer STARTTLS; use smtps:// or a server that supports it")
	}
	return nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// render builds the RFC 5322 message. Header values are single-line.
func (s *Sender) render(msg Message) []byte {
	var b strings.Builder
	b.WriteString("From: " + s.cfg.From.String() + "\r\n")
	b.WriteString("To: " + oneLine(msg.To) + "\r\n")
	b.WriteString("Subject: " + oneLine(msg.Subject) + "\r\n")
	b.WriteString("Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("\r\n")
	b.WriteString(strings.ReplaceAll(msg.Body, "\n", "\r\n"))
	return []byte(b.String())
}

var lineBreaks = strings.NewReplacer("\r", " ", "\n", " ")

func oneLine(s string) string { return lineBreaks.Replace(s) }
