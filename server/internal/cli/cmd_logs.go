package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// logEntry mirrors fnlogs.Entry (docs/logs.md).
type logEntry struct {
	ID           int64  `json:"id"`
	TS           int64  `json:"ts"`
	AppID        string `json:"appId"`
	DeploymentID string `json:"deploymentId,omitempty"`
	RequestID    string `json:"requestId,omitempty"`
	Kind         string `json:"kind"`
	Level        string `json:"level"`
	Message      string `json:"message,omitempty"`
	Method       string `json:"method,omitempty"`
	Path         string `json:"path,omitempty"`
	Status       int    `json:"status,omitempty"`
	WallMs       int64  `json:"wallMs,omitempty"`
	Outcome      string `json:"outcome,omitempty"`
}

const logsUsage = "logs <app> [--follow] [--since 10m] [--level debug|info|warn|error] [--request <id>] [--limit N] [--enable|--disable]"

// logs prints an app's function logs (GET /apps/{id}/logs), follows them
// live (SSE), or turns recording on or off (PATCH /apps/{id}).
func (c *ctx) logs(args []string) error {
	f, pos, err := parseArgs(args, flagSpec{"follow": false, "f": false, "since": true, "level": true,
		"request": true, "limit": true, "enable": false, "disable": false})
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 1, 1, logsUsage); err != nil {
		return err
	}
	follow := f["follow"] == "true" || f["f"] == "true"
	if f["enable"] == "true" && f["disable"] == "true" {
		return usageErr("give --enable or --disable, not both")
	}
	if lv := f["level"]; lv != "" && lv != "debug" && lv != "info" && lv != "warn" && lv != "error" {
		return usageErr("--level must be debug, info, warn or error")
	}
	q := url.Values{}
	for flag, param := range map[string]string{"since": "since", "level": "level", "request": "requestId", "limit": "limit"} {
		if v := f[flag]; v != "" {
			q.Set(param, v)
		}
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	a, err := cl.mustApp(pos[0])
	if err != nil {
		return err
	}

	if f["enable"] == "true" || f["disable"] == "true" {
		on := f["enable"] == "true"
		if err := cl.do("PATCH", "/apps/"+a.ID, map[string]bool{"logsEnabled": on}, nil); err != nil {
			return err
		}
		c.out(map[string]any{"ok": true, "app": a.Label, "logsEnabled": on}, func(w io.Writer) {
			if on {
				fmt.Fprintf(w, "%s: function logs on. Watch them with: hoard logs %s --follow\n", a.Label, a.Label)
			} else {
				fmt.Fprintf(w, "%s: function logs off (stored lines stay until they age out)\n", a.Label)
			}
		})
		return nil
	}

	if follow {
		if q.Get("limit") == "" {
			q.Set("limit", "20")
		}
		return c.followLogs(context.Background(), cl, a, q)
	}
	var res struct {
		Entries     []logEntry `json:"entries"`
		HasMore     bool       `json:"hasMore"`
		LogsEnabled bool       `json:"logsEnabled"`
	}
	if err := cl.do("GET", "/apps/"+a.ID+"/logs?"+q.Encode(), nil, &res); err != nil {
		return err
	}
	c.out(map[string]any{"ok": true, "app": a.Label, "logsEnabled": res.LogsEnabled, "entries": res.Entries, "hasMore": res.HasMore},
		func(w io.Writer) {
			for _, e := range res.Entries {
				printEntry(w, e)
			}
			if !res.LogsEnabled {
				fmt.Fprintf(c.Stderr, "note: function logs are off for %s; turn them on with: hoard logs %s --enable\n", a.Label, a.Label)
			} else if len(res.Entries) == 0 {
				fmt.Fprintln(c.Stderr, "no log lines match; call one of the app's functions, or widen --since/--level")
			}
		})
	return nil
}

// followLogs streams GET /apps/{id}/logs?follow=1 until ctx ends or the
// server ends the stream. Dropped connections reconnect after the last id
// seen. With --json every line on stdout is one JSON object: entries as-is,
// stream notices as {"event": "ready"|"dropped"|"end", ...}.
func (c *ctx) followLogs(ctx context.Context, cl *client, a *App, q url.Values) error {
	// The default client's timeout would cut a long tail.
	hc := &http.Client{Transport: c.HTTP.Transport}
	var last int64
	readyOnce := false
	for attempt := 0; ; attempt++ {
		qq := url.Values{}
		for k, v := range q {
			qq[k] = v
		}
		qq.Set("follow", "1")
		if last > 0 {
			qq.Set("after", strconv.FormatInt(last, 10))
		}
		req, err := http.NewRequestWithContext(ctx, "GET", cl.base+apiPrefix+"/apps/"+a.ID+"/logs?"+qq.Encode(), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+cl.tok)
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("User-Agent", "hoard-cli/"+c.Version)
		res, err := hc.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if attempt == 0 {
				return &cliError{code: ExitFailure, kind: "network", msg: fmt.Sprintf("cannot reach %s: %v", cl.base, unwrapURLErr(err))}
			}
			fmt.Fprintln(c.Stderr, "connection lost; retrying in 3s")
			if !sleepCtx(ctx, 3*time.Second) {
				return nil
			}
			continue
		}
		if res.StatusCode != http.StatusOK {
			data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
			res.Body.Close()
			var env struct {
				Error *apiErr `json:"error"`
			}
			if json.Unmarshal(data, &env) != nil || env.Error == nil {
				return notHoard(cl.base, res.StatusCode, data)
			}
			env.Error.Status = res.StatusCode
			return mapAPIError(env.Error)
		}
		end, err := c.readLogStream(res.Body, a, &last, &readyOnce)
		res.Body.Close()
		if end != "" {
			if end == "scope" {
				return &cliError{code: ExitAuth, kind: "unauthenticated", msg: "the server ended the tail: the API key was revoked or lost access to the org"}
			}
			return &cliError{code: ExitNotFound, kind: "not_found", msg: "the server ended the tail: app " + a.Label + " was deleted"}
		}
		if ctx.Err() != nil {
			return nil
		}
		fmt.Fprintln(c.Stderr, "stream ended; reconnecting in 3s", errSuffix(err))
		if !sleepCtx(ctx, 3*time.Second) {
			return nil
		}
	}
}

func errSuffix(err error) string {
	if err == nil {
		return ""
	}
	return "(" + err.Error() + ")"
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// readLogStream prints one SSE connection's events; it returns the end
// reason when the server closed the tail on purpose.
func (c *ctx) readLogStream(body io.Reader, a *App, last *int64, readyOnce *bool) (string, error) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var event, data string
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			event = line[len("event: "):]
		case strings.HasPrefix(line, "data: "):
			data = line[len("data: "):]
		case line == "" && event != "":
			if end := c.logEvent(event, data, a, last, readyOnce); end != "" {
				return end, nil
			}
			event, data = "", ""
		}
	}
	return "", sc.Err()
}

func (c *ctx) logEvent(event, data string, a *App, last *int64, readyOnce *bool) (end string) {
	switch event {
	case "entry":
		var e logEntry
		if json.Unmarshal([]byte(data), &e) != nil || e.ID <= *last {
			return ""
		}
		*last = e.ID
		if c.json {
			fmt.Fprintln(c.Stdout, data)
		} else {
			printEntry(c.Stdout, e)
		}
	case "ready":
		var r struct {
			LogsEnabled bool `json:"logsEnabled"`
		}
		_ = json.Unmarshal([]byte(data), &r)
		if c.json {
			fmt.Fprintf(c.Stdout, "{\"event\":\"ready\",\"logsEnabled\":%t}\n", r.LogsEnabled)
		} else if !*readyOnce {
			if r.LogsEnabled {
				fmt.Fprintf(c.Stderr, "following %s (Ctrl-C to stop)\n", a.Label)
			} else {
				fmt.Fprintf(c.Stderr, "following %s, but function logs are off; turn them on with: hoard logs %s --enable\n", a.Label, a.Label)
			}
		}
		*readyOnce = true
	case "dropped":
		if c.json {
			fmt.Fprintf(c.Stdout, "{\"event\":\"dropped\",%s\n", strings.TrimPrefix(data, "{"))
		} else {
			fmt.Fprintln(c.Stderr, "note: the tail fell behind and skipped some lines:", data)
		}
	case "end":
		var r struct {
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal([]byte(data), &r)
		if c.json {
			fmt.Fprintf(c.Stdout, "{\"event\":\"end\",\"reason\":%q}\n", r.Reason)
		}
		if r.Reason == "" {
			r.Reason = "ended"
		}
		return r.Reason
	}
	return ""
}

// printEntry writes one human line: time, level, short request id, then the
// console text or the request summary. Continuation lines are indented.
func printEntry(w io.Writer, e logEntry) {
	ts := time.UnixMilli(e.TS).Local().Format("15:04:05.000")
	rid := "-       "
	if len(e.RequestID) >= 8 {
		rid = e.RequestID[:8]
	}
	text := e.Message
	if e.Kind == "request" {
		text = fmt.Sprintf("%s %s %d %s %dms", e.Method, e.Path, e.Status, e.Outcome, e.WallMs)
		if e.Message != "" {
			text += ": " + e.Message
		}
	}
	text = strings.ReplaceAll(strings.TrimRight(text, "\n"), "\n", "\n"+strings.Repeat(" ", 29))
	fmt.Fprintf(w, "%s %-5s %s  %s\n", ts, e.Level, rid, text)
}
