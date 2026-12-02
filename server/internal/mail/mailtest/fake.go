// Package mailtest is a minimal SMTP server for tests: it records every
// message it accepts and can offer STARTTLS with a self-signed certificate.
package mailtest

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"io"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"
)

// Message is one accepted DATA transaction.
type Message struct {
	From string
	To   []string
	Data string
	// TLS reports whether the transaction ran after STARTTLS.
	TLS bool
}

// Server is a fake SMTP relay listening on 127.0.0.1.
type Server struct {
	// Addr is host:port.
	Addr string
	// Cert is the self-signed certificate offered by STARTTLS.
	Cert *x509.Certificate
	msgs chan Message
	ln   net.Listener
}

// Start serves on an ephemeral loopback port until t ends. withTLS makes it
// advertise and accept STARTTLS.
func Start(t *testing.T, withTLS bool) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Addr: ln.Addr().String(), msgs: make(chan Message, 100), ln: ln}
	var tlsCfg *tls.Config
	if withTLS {
		tlsCfg, s.Cert = selfSigned(t)
	}
	go s.accept(tlsCfg)
	t.Cleanup(func() { ln.Close() })
	return s
}

// Next waits for the next accepted message.
func (s *Server) Next(t *testing.T) Message {
	t.Helper()
	select {
	case m := <-s.msgs:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no mail arrived within 5s")
		return Message{}
	}
}

// Quiet reports whether no message arrives within d.
func (s *Server) Quiet(d time.Duration) bool {
	select {
	case m := <-s.msgs:
		s.msgs <- m
		return false
	case <-time.After(d):
		return true
	}
}

func (s *Server) accept(tlsCfg *tls.Config) {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.session(conn, tlsCfg)
	}
}

func (s *Server) session(conn net.Conn, tlsCfg *tls.Config) {
	defer conn.Close()
	var rw io.ReadWriter = conn
	r := bufio.NewReader(rw)
	write := func(line string) { _, _ = io.WriteString(rw, line+"\r\n") }
	write("220 fake.test ESMTP")
	var cur Message
	secure := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO":
			if tlsCfg != nil {
				write("250-fake.test")
				write("250 STARTTLS")
			} else {
				write("250 fake.test")
			}
		case "HELO":
			write("250 fake.test")
		case "STARTTLS":
			if tlsCfg == nil {
				write("502 not offered")
				continue
			}
			write("220 ready")
			tc := tls.Server(conn, tlsCfg)
			if err := tc.Handshake(); err != nil {
				return
			}
			rw = tc
			r = bufio.NewReader(rw)
			secure = true
		case "MAIL":
			cur = Message{From: between(arg, "FROM:"), TLS: secure}
			write("250 OK")
		case "RCPT":
			cur.To = append(cur.To, between(arg, "TO:"))
			write("250 OK")
		case "DATA":
			write("354 end with .")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			cur.Data = b.String()
			s.msgs <- cur
			write("250 queued")
		case "RSET", "NOOP":
			write("250 OK")
		case "QUIT":
			write("221 bye")
			return
		default:
			write(fmt.Sprintf("500 unknown %q", verb))
		}
	}
}

// between extracts the address from "FROM:<a@b>" style arguments.
func between(arg, prefix string) string {
	raw := strings.TrimSpace(arg)
	if len(raw) < len(prefix) || !strings.EqualFold(raw[:len(prefix)], prefix) {
		return ""
	}
	raw = strings.TrimSpace(raw[len(prefix):])
	raw = strings.TrimPrefix(raw, "<")
	raw, _, _ = strings.Cut(raw, ">")
	return raw
}

func selfSigned(t *testing.T) (*tls.Config, *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, cert
}
