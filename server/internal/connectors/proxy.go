package connectors

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/egress"
	"hoard.sharath.page/server/internal/store"
)

const (
	// MaxBodyBytes caps request and response bodies through a connector.
	MaxBodyBytes = 10 << 20
	callTimeout  = 60 * time.Second
	maxRedirects = 5

	// Headers between the runtime shim and the internal endpoint.
	TokenHeader = "X-Hoard-Connectors-Token"
	PathHeader  = "X-Hoard-Connector-Path"
	// ErrorHeader marks hoard-side failures (as opposed to upstream answers)
	// so the shim can throw them as ConnectorError.
	ErrorHeader = "X-Hoard-Connector-Error"
)

// callError is a hoard-side failure returned to the function as JSON.
type callError struct {
	status int
	code   string
	msg    string
}

func (e *callError) Error() string { return e.msg }

func writeCallError(w http.ResponseWriter, err error) {
	var ce *callError
	if !errors.As(err, &ce) {
		slog.Error("connector call", "err", err)
		ce = &callError{http.StatusInternalServerError, "internal", "The connector failed inside hoard. Try again."}
	}
	b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": ce.code, "message": ce.msg}})
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set(ErrorHeader, ce.code)
	w.WriteHeader(ce.status)
	w.Write(append(b, '\n'))
}

var errBlockedAddr = errors.New("connection base URL resolves to a private or reserved address")

// newUpstreamClient dials only public addresses (unless allowPrivate),
// ignores proxy env vars and never follows redirects on its own: each call
// decides via redirectPolicy in the request context.
func newUpstreamClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		var ips []netip.Addr
		if ip, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
			ips = []netip.Addr{ip}
		} else {
			rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if ips, err = net.DefaultResolver.LookupNetIP(rctx, "ip", host); err != nil {
				return nil, fmt.Errorf("resolve %s: %w", host, err)
			}
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("resolve %s: no addresses", host)
		}
		if !allowPrivate {
			for _, ip := range ips {
				if !egress.Allowed(ip) {
					return nil, fmt.Errorf("%w (%s → %s)", errBlockedAddr, host, ip.Unmap())
				}
			}
		}
		var lastErr error
		for _, ip := range ips {
			c, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.Unmap().String(), port))
			if err == nil {
				return c, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dial,
			ForceAttemptHTTP2:     true,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       60 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: callTimeout,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			pol, _ := req.Context().Value(redirectKey{}).(redirectPolicy)
			if pol == nil {
				return http.ErrUseLastResponse
			}
			if len(via) >= maxRedirects {
				return &callError{http.StatusBadGateway, "too_many_redirects", "The upstream API redirected too many times."}
			}
			return pol(req)
		},
	}
}

type redirectKey struct{}

// redirectPolicy vets one redirect hop.
type redirectPolicy func(req *http.Request) error

// pinnedRedirects follows redirects only to the same origin, under the base
// path and allowed by the binding's rules, so a redirect can neither carry
// the credential to another host nor reach an endpoint the manifest forbids.
func pinnedRedirects(base *url.URL, b *Binding) redirectPolicy {
	return func(req *http.Request) error {
		u := req.URL
		if u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) {
			return &callError{http.StatusBadGateway, "redirect_blocked",
				fmt.Sprintf("The upstream API redirected to %s://%s; connectors only follow redirects on %s.", u.Scheme, u.Host, base.Host)}
		}
		rel, err := relativePath(base, u.EscapedPath())
		if err != nil {
			return &callError{http.StatusBadGateway, "redirect_blocked", "The upstream API redirected outside the connection's base URL."}
		}
		if b != nil && !b.Permit(req.Method, rel) {
			return &callError{http.StatusBadGateway, "redirect_blocked",
				fmt.Sprintf("The upstream API redirected to %s %s, which hoard.json's allow rules don't permit.", req.Method, rel)}
		}
		return nil
	}
}

// relativePath strips the base path from an absolute upstream path.
func relativePath(base *url.URL, escaped string) (string, error) {
	dec, err := cleanPath(escaped)
	if err != nil {
		return "", err
	}
	bp := strings.TrimRight(base.Path, "/")
	if bp == "" {
		return dec, nil
	}
	if dec == bp {
		return "/", nil
	}
	if rest, ok := strings.CutPrefix(dec, bp+"/"); ok {
		return "/" + rest, nil
	}
	return "", errors.New("outside base path")
}

// Request headers never forwarded upstream: hop-by-hop, ambient credentials
// and hoard's own.
var dropRequest = map[string]bool{"Authorization": true, "Proxy-Authorization": true, "Cookie": true,
	"Host": true, "Connection": true, "Proxy-Connection": true, "Keep-Alive": true, "Te": true, "Trailer": true,
	"Transfer-Encoding": true, "Upgrade": true, "Content-Length": true, "Forwarded": true,
	"X-Forwarded-For": true, "X-Forwarded-Host": true, "X-Forwarded-Proto": true, "X-Real-Ip": true}

// Response headers never returned to the function.
var dropResponse = map[string]bool{"Set-Cookie": true, "Set-Cookie2": true, "Connection": true,
	"Keep-Alive": true, "Proxy-Authenticate": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true,
	"Alt-Svc": true}

// upstreamCall is one prepared call.
type upstreamCall struct {
	conn    *Connection
	binding *Binding // nil for connection tests
	method  string
	path    string // escaped, relative to base, starts with /
	query   string
	header  http.Header
	body    []byte
}

// do sends the call with the credential injected, refreshing and retrying
// once when an OAuth token is rejected.
func (s *Service) do(ctx context.Context, c upstreamCall) (*http.Response, error) {
	baseURL := c.conn.BaseURL
	composio := c.conn.Kind == KindComposio
	if composio {
		baseURL = s.composioAPI() // pinned by config, whatever the row says
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return nil, err
	}
	cred, err := s.credential(ctx, c.conn, false)
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, redirectKey{}, pinnedRedirects(base, c.binding))
	for attempt := 0; ; attempt++ {
		target := *base
		target.Path = strings.TrimRight(base.Path, "/") + mustUnescape(c.path)
		target.RawPath = strings.TrimRight(base.EscapedPath(), "/") + c.path
		target.RawQuery = c.query
		req, err := http.NewRequestWithContext(ctx, c.method, target.String(), bytes.NewReader(c.body))
		if err != nil {
			return nil, &callError{http.StatusBadRequest, "bad_request", "Could not build the upstream request: " + err.Error()}
		}
		if len(c.body) == 0 && (c.method == http.MethodGet || c.method == http.MethodHead) {
			req.Body = nil
		}
		for k, vs := range c.header {
			ck := http.CanonicalHeaderKey(k)
			if dropRequest[ck] || strings.HasPrefix(ck, "X-Hoard-") || (composio && composioDrop[ck]) {
				continue
			}
			req.Header[ck] = vs
		}
		if composio && len(c.body) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("User-Agent", userAgent(req.Header.Get("User-Agent")))
		s.injectAuth(req, c.conn, cred)
		res, err := s.upstream.Do(req)
		if err != nil {
			var ce *callError
			if errors.As(err, &ce) {
				return nil, ce
			}
			if errors.Is(err, errBlockedAddr) {
				return nil, &callError{http.StatusBadGateway, "upstream_blocked",
					fmt.Sprintf("Connection %s points at a private or reserved address, which connectors may not reach.", c.conn.Ref)}
			}
			if ctx.Err() != nil {
				return nil, &callError{http.StatusGatewayTimeout, "upstream_timeout", "The upstream API did not answer in time."}
			}
			return nil, &callError{http.StatusBadGateway, "upstream_unreachable",
				fmt.Sprintf("Could not reach %s: %s", base.Host, scrubErr(err))}
		}
		if res.StatusCode == http.StatusUnauthorized && attempt == 0 && c.conn.Kind == KindOAuth2 && cred.RefreshToken != "" {
			io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
			res.Body.Close()
			if cred, err = s.credential(ctx, c.conn, true); err != nil {
				return nil, err
			}
			continue
		}
		return res, nil
	}
}

// userAgent drops edge-runtime's "(…; SupabaseEdgeRuntime/…; ref=…)" stamp,
// which names the app, from a function-set User-Agent.
func userAgent(ua string) string {
	if i := strings.Index(ua, "SupabaseEdgeRuntime"); i >= 0 {
		if j := strings.LastIndex(ua[:i], "("); j >= 0 {
			ua = ua[:j]
		} else {
			ua = ""
		}
	}
	if ua = strings.TrimSpace(ua); ua == "" || strings.HasPrefix(ua, "Deno/") {
		return "hoard-connectors"
	}
	return ua
}

func mustUnescape(p string) string {
	d, err := url.PathUnescape(p)
	if err != nil {
		return p
	}
	return d
}

// injectAuth adds the credential to an upstream request.
func (s *Service) injectAuth(req *http.Request, c *Connection, cred *credential) {
	if c.Kind == KindOAuth2 {
		typ := cred.TokenType
		if typ == "" || strings.EqualFold(typ, "bearer") {
			typ = "Bearer"
		}
		req.Header.Set("Authorization", typ+" "+cred.AccessToken)
		return
	}
	if c.Kind == KindComposio {
		req.Header.Set("X-Api-Key", cred.Token)
		return
	}
	a := c.Auth
	if a == nil {
		a = &AuthConfig{Type: "bearer"}
	}
	switch a.Type {
	case "header":
		req.Header.Del(a.Header)
		req.Header.Set(a.Header, a.Prefix+cred.Token)
	case "basic":
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(a.Username+":"+cred.Token)))
	default:
		req.Header.Set("Authorization", "Bearer "+cred.Token)
	}
}

// scrubErr keeps the useful tail of a transport error without URLs (which
// could carry query parameters).
func scrubErr(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return err.Error()
}

// Internal serves the runtime shim's calls on hoard.internal:
// ANY /connectors/{binding} with the target path in X-Hoard-Connector-Path.
func (s *Service) Internal() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/connectors/{binding}", s.serveCall)
	return mux
}

func (s *Service) serveCall(w http.ResponseWriter, r *http.Request) {
	if err := s.call(w, r); err != nil {
		writeCallError(w, err)
	}
}

func (s *Service) call(w http.ResponseWriter, r *http.Request) error {
	appID, deployID, ok := s.opts.Tokens.CheckConnectorsToken(r.Header.Get(TokenHeader))
	if !ok {
		return &callError{http.StatusForbidden, "forbidden", "Invalid connectors token."}
	}
	ctx := r.Context()
	name := r.PathValue("binding")
	d, err := s.bindings(ctx, deployID)
	if err != nil {
		return err
	}
	if d == nil || d.AppID != appID {
		return &callError{http.StatusNotFound, "connector_not_declared",
			fmt.Sprintf(`env.CONNECTORS.%s: this deployment declares no connectors. Add {"connectors": {"%s": {"connection": "org:<name>"}}} to hoard.json at the app root and redeploy.`, name, name)}
	}
	b, ok := d.Manifest.Connectors[name]
	if !ok {
		names := make([]string, 0, len(d.Manifest.Connectors))
		for n := range d.Manifest.Connectors {
			names = append(names, n)
		}
		sort.Strings(names)
		return &callError{http.StatusNotFound, "connector_not_declared",
			fmt.Sprintf("env.CONNECTORS.%s is not declared in hoard.json (declared: %s).", name, strings.Join(names, ", "))}
	}
	orgID, policy, err := s.opts.AppPolicy(ctx, appID)
	if errors.Is(err, store.ErrNotFound) {
		return &callError{http.StatusNotFound, "not_found", "App not found."}
	}
	if err != nil {
		return err
	}
	if orgID != d.OrgID {
		return &callError{http.StatusForbidden, "forbidden", "Deployment does not belong to this app's org."}
	}
	if IsPublic(policy) && !d.Manifest.PublicData {
		return &callError{http.StatusForbidden, "public_data_not_acknowledged",
			`This app is public, so connector data would be visible to anyone. Protect it with an access policy, or add "publicData": true to hoard.json and redeploy.`}
	}

	raw := r.Header.Get(PathHeader)
	p, q, _ := strings.Cut(raw, "?")
	clean, err := cleanPath(p)
	if err != nil {
		return &callError{http.StatusBadRequest, "invalid_path",
			fmt.Sprintf("env.CONNECTORS.%s.fetch: %q: %v. Pass a path relative to the connection's base URL, like \"/user\".", name, raw, err)}
	}
	if !b.Permit(r.Method, clean) {
		return &callError{http.StatusForbidden, "not_allowed",
			fmt.Sprintf("env.CONNECTORS.%s: %s %s is not allowed by hoard.json (allow: %s; readOnly: %v).", name, r.Method, clean, describeRules(b), b.ReadOnly)}
	}

	conn, err := s.resolve(ctx, d, b)
	if err != nil {
		return err
	}
	if r.ContentLength > MaxBodyBytes {
		return &callError{http.StatusRequestEntityTooLarge, "request_too_large", "Connector request bodies are limited to 10 MB."}
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxBodyBytes+1))
	if err != nil {
		return &callError{http.StatusBadRequest, "bad_request", "Could not read the request body."}
	}
	if len(body) > MaxBodyBytes {
		return &callError{http.StatusRequestEntityTooLarge, "request_too_large", "Connector request bodies are limited to 10 MB."}
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if conn.Kind == KindComposio {
		uid, err := s.composioUser(r, appID, deployID, b)
		if err != nil {
			return err
		}
		cc, err := vetComposio(r.Method, clean, q, body, uid)
		if err != nil {
			return err
		}
		q = cc.query
		if cc.body != nil {
			body = cc.body
		}
		if cc.account != "" {
			if err := s.checkComposioAccount(ctx, conn, cc.account, uid); err != nil {
				return err
			}
		}
	}
	res, err := s.do(ctx, upstreamCall{conn: conn, binding: b, method: r.Method, path: p, query: q, header: r.Header, body: body})
	if err != nil {
		s.meter(d, int64(len(body)))
		return err
	}
	defer res.Body.Close()
	s.touch(conn.ID)
	if res.ContentLength > MaxBodyBytes {
		s.meter(d, int64(len(body)))
		return &callError{http.StatusBadGateway, "response_too_large",
			fmt.Sprintf("The upstream response is %d bytes; connectors return at most 10 MB. Request less (pagination, filters).", res.ContentLength)}
	}
	for k, vs := range res.Header {
		if dropResponse[k] || strings.HasPrefix(k, "X-Hoard-") {
			continue
		}
		w.Header()[k] = vs
	}
	w.WriteHeader(res.StatusCode)
	n, err := io.Copy(w, io.LimitReader(res.Body, MaxBodyBytes))
	s.meter(d, int64(len(body))+n)
	if err == nil && n == MaxBodyBytes {
		// Truncated: abort so the function sees a failed read, not a short body.
		var probe [1]byte
		if m, _ := res.Body.Read(probe[:]); m > 0 {
			panic(http.ErrAbortHandler)
		}
	}
	return nil
}

func (s *Service) meter(d *deploymentBindings, bytes int64) {
	if s.opts.OnUsage != nil {
		s.opts.OnUsage(d.OrgID, d.AppID, bytes)
	}
}

func describeRules(b *Binding) string {
	if len(b.Allow) == 0 {
		return "none"
	}
	return strings.Join(b.Allow, ", ")
}

// resolve finds the connection a binding names, enforcing ownership: owner
// connections are looked up in the account of the member who made this
// deployment, and only while they are still in the org.
func (s *Service) resolve(ctx context.Context, d *deploymentBindings, b *Binding) (*Connection, error) {
	scope, name := b.Ref()
	owner := ""
	if scope == ScopeOwner {
		owner = d.DeployerID
		if _, err := store.MemberRole(ctx, s.st.DB(), d.OrgID, owner); errors.Is(err, store.ErrNotFound) {
			return nil, &callError{http.StatusConflict, "connection_unavailable",
				fmt.Sprintf("%s belongs to the member who deployed this version, who is no longer in the org. Redeploy as a current member with their own %q connection, or switch to an org connection.", b.Connection, name)}
		} else if err != nil {
			return nil, err
		}
	}
	c, err := connByRef(ctx, s.st.DB(), d.OrgID, owner, name)
	if errors.Is(err, store.ErrNotFound) {
		who := "the org"
		if scope == ScopeOwner {
			who = "the deploying member's account"
		}
		return nil, &callError{http.StatusConflict, "connection_missing",
			fmt.Sprintf("Connection %s no longer exists in %s. Recreate it or change hoard.json.", b.Connection, who)}
	}
	if err != nil {
		return nil, err
	}
	switch {
	case b.As != "" && c.Kind != KindComposio:
		return nil, &callError{http.StatusConflict, "connection_kind_mismatch",
			fmt.Sprintf(`hoard.json gives %s "as": %q, which only composio connections take, but %s is now a %s connection. Fix hoard.json or the connection.`, b.Connection, b.As, c.Ref, c.Kind)}
	case c.Kind == KindMCP:
		return nil, &callError{http.StatusNotImplemented, "not_supported", "MCP connections aren't supported yet."}
	case c.Status == StatusPending:
		return nil, &callError{http.StatusConflict, "connection_not_ready",
			fmt.Sprintf("Connection %s hasn't been authorized yet; its owner must finish connecting it.", c.Ref)}
	case c.Status == StatusError:
		return nil, &callError{http.StatusConflict, "connection_error",
			fmt.Sprintf("Connection %s needs attention from its owner: %s", c.Ref, c.LastError)}
	}
	return c, nil
}
