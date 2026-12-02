// Package tlsserve builds the ACME certificate manager shared by hoard's
// direct HTTPS mode and the relay's control certificate. Certificates are
// issued on demand (TLS-ALPN-01 by default, HTTP-01 on the plain listener)
// for names that HostPolicy accepts, and cached on disk.
package tlsserve

import (
	"context"
	"errors"
	"fmt"
	"os"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

// Options configures a Manager.
type Options struct {
	// Email is the ACME account contact (optional).
	Email string
	// DirectoryURL is the ACME directory (Let's Encrypt prod, staging, or custom).
	DirectoryURL string
	// CertDir caches certificates and the account key.
	CertDir string
	// HostPolicy decides which names may get certificates. Required: without
	// it any SNI value would trigger an issuance and burn CA rate limits.
	HostPolicy func(ctx context.Context, host string) error
}

// New returns a Manager. Its TLSConfig accepts tls-alpn-01 challenges and
// its HTTPHandler answers http-01 challenges. Accepting the CA's terms of
// service is implied: hoard runs unattended.
func New(o Options) (*autocert.Manager, error) {
	if o.HostPolicy == nil {
		return nil, errors.New("tlsserve: HostPolicy is required")
	}
	if o.CertDir == "" {
		return nil, errors.New("tlsserve: CertDir is required")
	}
	if err := os.MkdirAll(o.CertDir, 0o700); err != nil {
		return nil, fmt.Errorf("certificate cache: %w", err)
	}
	m := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		Cache:      autocert.DirCache(o.CertDir),
		HostPolicy: o.HostPolicy,
		Email:      o.Email,
	}
	if o.DirectoryURL != "" {
		m.Client = &acme.Client{DirectoryURL: o.DirectoryURL}
	}
	return m, nil
}
