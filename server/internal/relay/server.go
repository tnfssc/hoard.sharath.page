package relay

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/hashicorp/yamux"

	"hoard.sharath.page/server/internal/config"
)

// helloPrefix opens the control link handshake: "hoard-relay/1 <token>\n",
// answered by "ok\n" or "err <reason>\n". Only then does yamux start.
const helloPrefix = "hoard-relay/1 "

const (
	controlHandshakeTimeout = 10 * time.Second
	streamWriteTimeout      = 10 * time.Second
	// yamuxKeepAlive pings the agent; a missed pong closes the session.
	yamuxKeepAlive = 15 * time.Second
)

// Options are the relay's limits and identities.
type Options struct {
	Tokens       []config.RelayToken
	MaxStreams   int
	IdleTimeout  time.Duration
	HelloTimeout time.Duration
	HelloMax     int
	Log          *slog.Logger
}

// Server routes public TLS connections to home agents over yamux.
type Server struct {
	opts   Options
	grants grants
	reg    *registry
	log    *slog.Logger
}

// NewServer returns a relay that accepts the tokens in opts.
func NewServer(opts Options) *Server {
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	return &Server{opts: opts, grants: newGrants(opts.Tokens), reg: newRegistry(), log: opts.Log}
}

// Serve runs the public and control loops until ctx ends, then closes both
// listeners. public takes raw TCP; control must already be TLS.
func (s *Server) Serve(ctx context.Context, public, control net.Listener) error {
	errc := make(chan error, 2)
	go func() { errc <- s.servePublic(public) }()
	go func() { errc <- s.serveControl(control) }()
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, net.ErrClosed) {
			public.Close()
			control.Close()
			return err
		}
	}
	public.Close()
	control.Close()
	return nil
}

// Agents reports how many home agents are connected.
func (s *Server) Agents() int { return s.reg.count() }

func (s *Server) servePublic(ln net.Listener) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			s.log.Warn("accept public", "err", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go s.handlePublic(c)
	}
}

func (s *Server) serveControl(ln net.Listener) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			s.log.Warn("accept control", "err", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go s.handleControl(c)
	}
}

// handlePublic reads the ClientHello, picks the agent for its SNI and splices
// the connection to a stream. TLS is never terminated here.
func (s *Server) handlePublic(c net.Conn) {
	_ = c.SetReadDeadline(time.Now().Add(s.opts.HelloTimeout))
	raw, sni, err := ReadClientHello(c, s.opts.HelloMax)
	if err != nil {
		s.log.Debug("public: no usable ClientHello", "from", c.RemoteAddr(), "err", err)
		c.Close()
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	sess := s.reg.route(sni)
	if sess == nil {
		s.log.Debug("public: no agent for host", "host", sni, "from", c.RemoteAddr())
		c.Close()
		return
	}
	if !sess.acquire() {
		s.log.Warn("public: agent at stream limit", "token", sess.grant.id, "limit", sess.max)
		c.Close()
		return
	}
	defer sess.release()
	st, err := sess.mux.OpenStream()
	if err != nil {
		s.log.Warn("public: open stream", "token", sess.grant.id, "err", err)
		c.Close()
		return
	}
	_ = st.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
	if err := WriteProxyHeader(st, c.RemoteAddr(), c.LocalAddr()); err != nil {
		st.Close()
		c.Close()
		return
	}
	if _, err := st.Write(raw); err != nil {
		st.Close()
		c.Close()
		return
	}
	_ = st.SetWriteDeadline(time.Time{})
	splice(c, st, s.opts.IdleTimeout)
}

// handleControl authenticates a home agent and keeps its yamux session in
// the registry until it drops or a newer agent with the same token replaces it.
func (s *Server) handleControl(c net.Conn) {
	log := s.log.With("from", c.RemoteAddr())
	_ = c.SetDeadline(time.Now().Add(controlHandshakeTimeout))
	line, err := readLine(c, 512)
	if err != nil {
		log.Debug("control: no hello", "err", err)
		c.Close()
		return
	}
	token, ok := strings.CutPrefix(line, helloPrefix)
	if !ok {
		_, _ = io.WriteString(c, "err unsupported hello\n")
		c.Close()
		return
	}
	g, ok := s.grants.authorize(token)
	if !ok {
		log.Warn("control: rejected token")
		_, _ = io.WriteString(c, "err unauthorized\n")
		c.Close()
		return
	}
	if _, err := io.WriteString(c, "ok\n"); err != nil {
		c.Close()
		return
	}
	mux, err := yamux.Server(c, yamuxConfig())
	if err != nil {
		c.Close()
		return
	}
	_ = c.SetDeadline(time.Time{})
	// Agents never open streams toward the relay. Drain and close any that do.
	go func() {
		for {
			st, err := mux.AcceptStream()
			if err != nil {
				return
			}
			st.Close()
		}
	}()

	sess := &session{grant: g, mux: mux, max: int64(s.opts.MaxStreams)}
	if old := s.reg.put(sess); old != nil {
		log.Info("control: newer agent replaces old", "token", g.id)
		old.mux.Close()
	}
	log.Info("agent connected", "token", g.id, "suffixes", g.suffixes)
	<-mux.CloseChan()
	s.reg.remove(sess)
	log.Info("agent disconnected", "token", g.id)
}

// readLine reads up to a newline, byte by byte, so nothing past the line is
// consumed from the control connection.
func readLine(r io.Reader, max int) (string, error) {
	var b [1]byte
	var out []byte
	for {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return "", err
		}
		if b[0] == '\n' {
			return strings.TrimSuffix(string(out), "\r"), nil
		}
		if len(out) >= max {
			return "", errors.New("line too long")
		}
		out = append(out, b[0])
	}
}

func yamuxConfig() *yamux.Config {
	c := yamux.DefaultConfig()
	c.LogOutput = io.Discard
	c.KeepAliveInterval = yamuxKeepAlive
	c.ConnectionWriteTimeout = 10 * time.Second
	return c
}
