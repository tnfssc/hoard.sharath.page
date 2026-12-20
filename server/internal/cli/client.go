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

// apiErr is the server's error envelope plus the HTTP status.
type apiErr struct {
	Status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

// do sends a request; body may be nil, []byte or a JSON-encodable value.
func (cl *client) do(method, path string, body any, out any) error {
	var rd io.Reader
	ctype := ""
	switch b := body.(type) {
	case nil:
	case []byte:
		rd, ctype = bytes.NewReader(b), "application/octet-stream"
	default:
		j, err := json.Marshal(b)
		if err != nil {
			return err
		}
		rd, ctype = bytes.NewReader(j), "application/json"
	}
	req, err := http.NewRequest(method, cl.base+apiPrefix+path, rd)
	if err != nil {
		return err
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
			hint: "check the server URL (hoard whoami shows it; fix with hoard login --url or HOARD_URL) and that the server is running"}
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

// doStream sends an io.Reader body of known contentLength without buffering it in memory.
func (cl *client) doStream(method, path string, body io.Reader, contentLength int64, contentType string, out any) error {
	req, err := http.NewRequest(method, cl.base+apiPrefix+path, body)
	if err != nil {
		return err
	}
	if contentLength >= 0 {
		req.ContentLength = contentLength
	}
	req.Header.Set("Authorization", "Bearer "+cl.tok)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "hoard-cli/"+cl.c.Version)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := cl.c.HTTP.Do(req)
	if err != nil {
		return &cliError{code: ExitFailure, kind: "network", msg: fmt.Sprintf("cannot reach %s: %v", cl.base, unwrapURLErr(err)),
			hint: "check the server URL (hoard whoami shows it; fix with hoard login --url or HOARD_URL) and that the server is running"}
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
	msg := fmt.Sprintf("unexpected HTTP %d from %s (not a hoard API response): %s", status, base, snippet)
	code := ExitFailure
	if status == http.StatusRequestEntityTooLarge {
		code = ExitLimit
		msg = fmt.Sprintf("HTTP 413 from %s: a proxy in front of hoard refused the upload size", base)
	}
	return &cliError{code: code, kind: "unexpected_response", msg: msg,
		hint: "the URL must be the hoard control plane (the console's address, not an app's); check it with hoard whoami"}
}

// mapAPIError turns server errors into exit codes and a next step.
func mapAPIError(e *apiErr) error {
	ce := &cliError{code: ExitFailure, kind: e.Code, msg: e.Message}
	switch e.Code {
	case "unauthenticated":
		ce.code = ExitAuth
		ce.hint = "the API key is missing, revoked or wrong; create a new key in the console (API keys page) and run hoard login"
	case "forbidden", "banned":
		ce.code = ExitAuth
		ce.hint = "your role can't do this: deleting apps and changing access policies need an org admin"
	case "no_active_org":
		ce.code = ExitAuth
		ce.hint = "the key's organization is gone; create a key in an org you belong to"
	case "not_found":
		ce.code = ExitNotFound
		ce.hint = "check the app with hoard apps list (and deployments with hoard deployments <app>)"
	case "label_taken":
		ce.code = ExitConflict
		ce.hint = "your organization already has an app with that label; pick another"
	case "invalid_label":
		ce.code = ExitUsage
		ce.hint = "labels are 3-40 chars of a-z, 0-9 and single hyphens, starting with a letter"
	case "quota_exceeded":
		ce.code = ExitLimit
		ce.hint = "hoard usage shows the org's limits; delete apps or files, or ask a platform admin to raise the quota"
	case "too_large":
		ce.code = ExitLimit
		ce.hint = "shrink the app (large media belongs elsewhere); hoard validate shows totals"
	case "invalid_bundle", "invalid_path", "too_many_files":
		ce.code = ExitInvalid
		ce.hint = "run hoard validate <dir> to see what the server rejects"
	case "invalid_manifest", "connection_not_found", "public_data_required":
		ce.code = ExitInvalid
		ce.hint = "hoard.json declares connectors the server can't use; see docs/connectors.md and ask the user which connection to bind"
	case "no_previous":
		ce.code = ExitNotFound
		ce.hint = "there is no older deployment; hoard deployments <app> lists them"
	case "invalid", "invalid_policy":
		ce.code = ExitUsage
	case "rate_limited":
		ce.hint = "wait a minute and retry"
	case "internal":
		ce.hint = "server-side failure; check the hoard server log"
	}
	return ce
}

// App and Deployment mirror the server's JSON (apps.App, apps.Deployment).
type App struct {
	ID                 string          `json:"id"`
	Label              string          `json:"label"`
	Name               string          `json:"name"`
	AccessPolicy       json.RawMessage `json:"accessPolicy"`
	ActiveDeploymentID *string         `json:"activeDeploymentId"`
	KVBytes            int64           `json:"kvBytes"`
	CreatedAt          int64           `json:"createdAt"`
	UpdatedAt          int64           `json:"updatedAt"`
	URL                string          `json:"url"`
}

type Deployment struct {
	ID        string `json:"id"`
	CreatedAt int64  `json:"createdAt"`
	FileCount int    `json:"fileCount"`
	Size      int64  `json:"size"`
	Status    string `json:"status"`
	Source    string `json:"source"`
	Note      string `json:"note"`
	Active    bool   `json:"active"`
}

type deployResult struct {
	App        *App        `json:"app"`
	Deployment *Deployment `json:"deployment"`
}

func (cl *client) listApps() ([]App, error) {
	var out struct {
		Apps []App `json:"apps"`
	}
	err := cl.do("GET", "/apps", nil, &out)
	return out.Apps, err
}

// findApp resolves a label or id; nil without error when it doesn't exist.
func (cl *client) findApp(ref string) (*App, error) {
	ref = strings.ToLower(strings.TrimSpace(ref))
	list, err := cl.listApps()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Label == ref || list[i].ID == ref {
			return &list[i], nil
		}
	}
	return nil, nil
}

func (cl *client) mustApp(ref string) (*App, error) {
	a, err := cl.findApp(ref)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, &cliError{code: ExitNotFound, kind: "not_found", msg: fmt.Sprintf("no app %q in this organization", ref),
			hint: "hoard apps list shows your apps; hoard deploy <dir> --app " + ref + " --create creates it"}
	}
	return a, nil
}
