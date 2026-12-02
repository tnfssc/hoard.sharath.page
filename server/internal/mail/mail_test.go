package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"testing"

	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/mail/mailtest"
)

func senderFor(t *testing.T, raw string) *Sender {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	from, err := mail.ParseAddress("Hoard <no-reply@hoard.test>")
	if err != nil {
		t.Fatal(err)
	}
	return New(config.Mail{URL: u, From: from})
}

func TestDisabledRefuses(t *testing.T) {
	if err := New(config.Mail{}).Send(context.Background(), Message{To: "a@x.io"}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("got %v, want ErrDisabled", err)
	}
}

func TestSendPlain(t *testing.T) {
	fake := mailtest.Start(t, false)
	s := senderFor(t, "smtp://"+fake.Addr)
	msg := ResetMessage("bob@x.io", "http://hoard.test/reset-password#token=abc", 30)
	msg.Subject += "\r\nBcc: evil@x.io" // header injection must stay on one line
	if err := s.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	got := fake.Next(t)
	if got.From != "no-reply@hoard.test" || len(got.To) != 1 || got.To[0] != "bob@x.io" || got.TLS {
		t.Fatalf("envelope: %+v", got)
	}
	if strings.Contains(got.Data, "\r\nBcc:") || !strings.Contains(got.Data, `From: "Hoard" <no-reply@hoard.test>`) {
		t.Fatalf("headers:\n%s", got.Data)
	}
	if !strings.Contains(got.Data, "http://hoard.test/reset-password#token=abc") || !strings.Contains(got.Data, "30 minutes") {
		t.Fatalf("body:\n%s", got.Data)
	}
}

func TestSendSTARTTLS(t *testing.T) {
	fake := mailtest.Start(t, true)
	s := senderFor(t, "smtp://"+fake.Addr)
	// The fake certificate is self-signed: trust it explicitly, keep the name check.
	pool := x509.NewCertPool()
	pool.AddCert(fake.Cert)
	s.tlsConfig = func(host string) *tls.Config {
		return &tls.Config{RootCAs: pool, ServerName: host, MinVersion: tls.VersionTLS12}
	}
	if err := s.Send(context.Background(), InviteMessage("carol@x.io", "http://hoard.test/invite/inv_1", "Acme", "member")); err != nil {
		t.Fatal(err)
	}
	got := fake.Next(t)
	if !got.TLS {
		t.Fatal("message was not sent after STARTTLS")
	}
	if len(got.To) != 1 || !strings.Contains(got.Data, "Acme") {
		t.Fatalf("message: %+v", got)
	}
}

func TestRefusesPlaintextOffLoopback(t *testing.T) {
	// A remote smtp:// server that does not offer STARTTLS must be refused
	// before AUTH or MAIL FROM. net.Pipe stands in for the remote server.
	client, server := net.Pipe()
	defer client.Close()
	go func() {
		defer server.Close()
		w := bufio.NewWriter(server)
		r := bufio.NewReader(server)
		w.WriteString("220 mail.example.com ESMTP\r\n")
		w.Flush()
		if _, err := r.ReadString('\n'); err != nil { // EHLO
			return
		}
		w.WriteString("250 mail.example.com\r\n") // no STARTTLS
		w.Flush()
	}()
	c, err := smtp.NewClient(client, "mail.example.com")
	if err != nil {
		t.Fatal(err)
	}
	s := senderFor(t, "smtp://mail.example.com:587")
	if err := s.upgrade(c, "mail.example.com"); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("upgrade without STARTTLS: %v", err)
	}
}

func TestLoopback(t *testing.T) {
	for host, want := range map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true, "mail.example.com": false, "10.0.0.5": false} {
		if got := isLoopback(host); got != want {
			t.Errorf("isLoopback(%q) = %v", host, got)
		}
	}
}

func TestRenderKeepsHeadersOneLine(t *testing.T) {
	s := senderFor(t, "smtp://127.0.0.1:2525")
	m := InviteMessage("a@x.io", "http://h/invite/i", "Evil\nBcc: x@y.io", "member")
	out := string(s.render(m))
	if strings.Contains(out, "\nBcc:") || strings.Contains(out, "\rBcc:") {
		t.Fatalf("header injected:\n%s", out)
	}
	if !strings.Contains(out, "\r\n\r\nYou were invited") {
		t.Fatalf("body not separated by blank line:\n%s", out)
	}
}
