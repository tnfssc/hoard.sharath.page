package config

import (
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"strings"
)

// Mail is optional outbound email (password reset, invitations). Hoard runs
// fine without it: links are then shown to admins to hand over.
type Mail struct {
	// URL is SMTP_URL: smtp://[user:pass@]host[:587] for STARTTLS, or
	// smtps://[user:pass@]host[:465] for implicit TLS. Nil disables mail.
	URL *url.URL
	// From is MAIL_FROM.
	From *mail.Address
}

// Enabled reports whether SMTP_URL is set.
func (m Mail) Enabled() bool { return m.URL != nil }

// loadMail validates SMTP_URL and MAIL_FROM. Both or neither: a sender
// address without a server, or a server without a sender, is a deploy error.
func loadMail(get func(key, def string) string) (Mail, []error) {
	raw := get("SMTP_URL", "")
	from := get("MAIL_FROM", "")
	if raw == "" && from == "" {
		return Mail{}, nil
	}
	if raw == "" {
		return Mail{}, []error{fmt.Errorf("MAIL_FROM is set but SMTP_URL is not")}
	}
	var errs []error
	var m Mail
	u, err := url.Parse(raw)
	switch {
	case err != nil || (u.Scheme != "smtp" && u.Scheme != "smtps") || u.Hostname() == "":
		errs = append(errs, fmt.Errorf("SMTP_URL must look like smtp://user:pass@host:587 or smtps://user:pass@host:465"))
	case (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "":
		errs = append(errs, fmt.Errorf("SMTP_URL takes no path, query or fragment"))
	default:
		port := u.Port()
		if port == "" {
			port = map[string]string{"smtp": "587", "smtps": "465"}[u.Scheme]
		}
		if n, err := net.LookupPort("tcp", port); err != nil || n < 1 {
			errs = append(errs, fmt.Errorf("SMTP_URL has an invalid port"))
		}
		u.Host = net.JoinHostPort(u.Hostname(), port)
		u.Path = ""
		m.URL = u
	}
	if from == "" {
		errs = append(errs, fmt.Errorf("MAIL_FROM is required when SMTP_URL is set"))
	} else if a, err := mail.ParseAddress(from); err != nil || strings.ContainsAny(from, "\r\n") {
		errs = append(errs, fmt.Errorf("MAIL_FROM must be an email address, got %q", from))
	} else {
		m.From = a
	}
	if len(errs) > 0 {
		return Mail{}, errs
	}
	return m, nil
}
