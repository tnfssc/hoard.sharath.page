package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const apiPrefix = "/_hoard/api/v1"

type client struct {
	c    *ctx
	base string
	tok  string
}

func (c *ctx) client() (*client, error) {
	cfg, err := c.loadConfig()
	if err != nil {
		return nil, err
	}
	return &client{c: c, base: cfg.URL, tok: cfg.Token}, nil
}

type streamBody struct {
	r           io.Reader
	size        int64
	contentType string
}

type apiErr struct {
	Status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (cl *client) do(method, path string, body any, out any) error {
	var rd io.Reader
	var size int64 = -1
	ctype := ""
	switch b := body.(type) {
	case nil:
	case streamBody:
		rd, size, ctype = b.r, b.size, b.contentType
	case []byte:
		rd, size, ctype = bytes.NewReader(b), int64(len(b)), "application/octet-stream"
	default:
		j, err := json.Marshal(b)
		if err != nil {
			return err
		}
		rd, size, ctype = bytes.NewReader(j), int64(len(j)), "application/json"
	}
	req, err := http.NewRequest(method, cl.base+apiPrefix+path, rd)
	if err != nil {
		return err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	req.Header.Set("Authorization", "Bearer "+cl.tok)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "hoard-cli/"+cl.c.Version)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	res, err := cl.c.HTTP.Do(req)
	if err != nil {
		return &cliError{code: ExitFailure, kind: "network", msg: fmt.Sprintf("cannot reach %s: %v", cl.base, unwrapURLErr(err)),
			hint: "check the server URL (hoard whoami) and that the server is running"}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(data, out); err != nil {
			return notHoard(cl.base, res.StatusCode, data)
		}
		return nil
	}
	var env struct {
		Error *apiErr `json:"error"`
	}
	if json.Unmarshal(data, &env) != nil || env.Error == nil {
		return notHoard(cl.base, res.StatusCode, data)
	}
	env.Error.Status = res.StatusCode
	return mapAPIError(env.Error)
}

func unwrapURLErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func notHoard(base string, status int, body []byte) error {
	snippet := strings.TrimSpace(string(body))
	if len(snippet) > 120 {
		snippet = snippet[:120] + "..."
	}
	msg := fmt.Sprintf("unexpected HTTP %d from %s: %s", status, base, snippet)
	code := ExitFailure
	if status == http.StatusRequestEntityTooLarge {
		code = ExitLimit
		msg = fmt.Sprintf("HTTP 413 from %s: proxy refused upload size", base)
	}
	return &cliError{code: code, kind: "unexpected_response", msg: msg, hint: "check your URL with hoard whoami"}
}

func mapAPIError(e *apiErr) error {
	ce := &cliError{code: ExitFailure, kind: e.Code, msg: e.Message}
	switch e.Code {
	case "unauthenticated":
		ce.code = ExitAuth
		ce.hint = "create an API key in the console (API keys page) and run hoard login"
	case "banned", "forbidden":
		ce.code = ExitAuth
	case "not_found":
		ce.code = ExitNotFound
	case "quota_exceeded", "too_large":
		ce.code = ExitLimit
	case "invalid", "invalid_ttl":
		ce.code = ExitInvalid
	}
	return ce
}
