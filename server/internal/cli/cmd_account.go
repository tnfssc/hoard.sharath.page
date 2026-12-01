package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
	"time"
)

type meResponse struct {
	User *struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	} `json:"user"`
	Via       string `json:"via"`
	ActiveOrg *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Slug string `json:"slug"`
		Role string `json:"role"`
	} `json:"activeOrg"`
}

func (cl *client) me() (*meResponse, error) {
	var me meResponse
	if err := cl.do("GET", "/me", nil, &me); err != nil {
		return nil, err
	}
	if me.User == nil {
		return nil, mapAPIError(&apiErr{Code: "unauthenticated", Message: "the server did not accept the API key"})
	}
	return &me, nil
}

func (c *ctx) login(args []string) error {
	f, pos, err := parseArgs(args, flagSpec{"url": true, "token": true})
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 0, 1, "login --url <base-url> [--token hrd_...]"); err != nil {
		return err
	}
	raw := f["url"]
	if raw == "" && len(pos) == 1 {
		raw = pos[0]
	}
	if raw == "" {
		raw = c.Getenv("HOARD_URL")
	}
	if raw == "" {
		return usageErr("usage: hoard login --url <base-url> [--token hrd_...]")
	}
	base, err := normalizeURL(raw)
	if err != nil {
		return err
	}
	// Token sources, most explicit first: --token, piped stdin, HOARD_TOKEN,
	// then a prompt on a terminal.
	tok := f["token"]
	if tok == "-" {
		tok = ""
	}
	tty := isTerminal(c.Stdin)
	if tok == "" && !tty && c.Stdin != nil {
		line, _ := bufio.NewReader(c.Stdin).ReadString('\n')
		tok = line
	}
	if strings.TrimSpace(tok) == "" {
		tok = c.Getenv("HOARD_TOKEN")
	}
	if strings.TrimSpace(tok) == "" && tty {
		fmt.Fprint(c.Stderr, "API key (hrd_..., from the console's API keys page): ")
		line, _ := bufio.NewReader(c.Stdin).ReadString('\n')
		tok = line
	}
	tok = strings.TrimSpace(tok)
	if !strings.HasPrefix(tok, "hrd_") {
		return &cliError{code: ExitUsage, kind: "usage", msg: "API keys start with hrd_",
			hint: "create one in the hoard console (API keys page); pass it with --token, HOARD_TOKEN or on stdin"}
	}
	cl := &client{c: c, base: base, tok: tok}
	me, err := cl.me()
	if err != nil {
		return err
	}
	p, err := c.writeConfig(Config{URL: base, Token: tok})
	if err != nil {
		return err
	}
	org := ""
	if me.ActiveOrg != nil {
		org = me.ActiveOrg.Name
	}
	var shadow []string
	envTok := strings.TrimSpace(c.Getenv("HOARD_TOKEN"))
	foreign := envTok != "" && !strings.HasPrefix(envTok, "hrd_") // ignored by loadConfig
	if v := strings.TrimSpace(c.Getenv("HOARD_URL")); v != "" && v != base && !foreign {
		shadow = append(shadow, "HOARD_URL")
	}
	if envTok != "" && envTok != tok && !foreign {
		shadow = append(shadow, "HOARD_TOKEN")
	}
	warning := ""
	if len(shadow) > 0 {
		warning = strings.Join(shadow, " and ") + " set in the environment override this login; unset them (e.g. `unset HOARD_URL HOARD_TOKEN`) for hoard commands to use it"
	}
	c.out(map[string]any{"ok": true, "url": base, "email": me.User.Email, "org": me.ActiveOrg, "config": p, "warning": warning}, func(w io.Writer) {
		fmt.Fprintf(w, "Logged in to %s as %s (org %s). Saved to %s\n", base, me.User.Email, org, p)
		if warning != "" {
			fmt.Fprintln(c.Stderr, "warning:", warning)
		}
	})
	return nil
}

func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func (c *ctx) logout(args []string) error {
	if err := wantArgs(args, 0, 0, "logout"); err != nil {
		return err
	}
	p, err := c.configPath()
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	c.out(map[string]any{"ok": true}, func(w io.Writer) {
		fmt.Fprintf(w, "Removed %s. Revoke the key in the console if it may have leaked.\n", p)
	})
	return nil
}

func (c *ctx) whoami(args []string) error {
	if err := wantArgs(args, 0, 0, "whoami"); err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	me, err := cl.me()
	if err != nil {
		return err
	}
	c.out(map[string]any{"ok": true, "url": cl.base, "email": me.User.Email, "via": me.Via, "org": me.ActiveOrg}, func(w io.Writer) {
		src := ""
		if c.urlFromEnv != "" {
			src = " (from HOARD_URL)"
		}
		fmt.Fprintf(w, "server: %s%s\nuser:   %s\n", cl.base, src, me.User.Email)
		if me.ActiveOrg != nil {
			fmt.Fprintf(w, "org:    %s (%s, %s)\n", me.ActiveOrg.Name, me.ActiveOrg.Slug, me.ActiveOrg.Role)
		}
	})
	return nil
}

func (c *ctx) apps(args []string) error {
	sub := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	switch sub {
	case "list", "ls":
		if err := wantArgs(args, 0, 0, "apps list"); err != nil {
			return err
		}
		cl, err := c.client()
		if err != nil {
			return err
		}
		list, err := cl.listApps()
		if err != nil {
			return err
		}
		c.out(map[string]any{"ok": true, "apps": list}, func(w io.Writer) {
			if len(list) == 0 {
				fmt.Fprintln(w, "No apps yet. Deploy one: hoard deploy <dir> --app <label> --create")
				return
			}
			tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "LABEL\tURL\tDEPLOYMENT\tACCESS\tID")
			for _, a := range list {
				dep := "-"
				if a.ActiveDeploymentID != nil {
					dep = *a.ActiveDeploymentID
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", a.Label, orDash(a.URL), dep, accessMode(a), a.ID)
			}
			tw.Flush()
		})
		return nil
	case "create":
		f, pos, err := parseArgs(args, flagSpec{"name": true})
		if err != nil {
			return err
		}
		if err := wantArgs(pos, 0, 1, "apps create [<label>] [--name <name>]"); err != nil {
			return err
		}
		cl, err := c.client()
		if err != nil {
			return err
		}
		label := ""
		if len(pos) == 1 {
			label = pos[0]
		}
		a, err := cl.createApp(label, f["name"])
		if err != nil {
			return err
		}
		c.out(map[string]any{"ok": true, "app": a}, func(w io.Writer) {
			fmt.Fprintf(w, "Created %s (%s). Deploy with: hoard deploy <dir> --app %s\n  %s\n", a.Label, a.ID, a.Label, orDash(a.URL))
		})
		return nil
	case "delete", "rm":
		f, pos, err := parseArgs(args, flagSpec{"yes": false})
		if err != nil {
			return err
		}
		if err := wantArgs(pos, 1, 1, "apps delete <app> --yes"); err != nil {
			return err
		}
		if f["yes"] != "true" {
			return usageErr("deleting %s removes its files, deployments and KV data for good; add --yes to confirm", pos[0])
		}
		cl, err := c.client()
		if err != nil {
			return err
		}
		a, err := cl.mustApp(pos[0])
		if err != nil {
			return err
		}
		if err := cl.do("DELETE", "/apps/"+a.ID, nil, nil); err != nil {
			return err
		}
		c.out(map[string]any{"ok": true, "deleted": a.ID, "label": a.Label}, func(w io.Writer) {
			fmt.Fprintf(w, "Deleted %s (%s) with its files and KV data.\n", a.Label, a.ID)
		})
		return nil
	}
	return usageErr("unknown apps command %q (want list, create or delete)", sub)
}

func (cl *client) createApp(label, name string) (*App, error) {
	var out struct {
		App *App `json:"app"`
	}
	body := map[string]string{"label": strings.ToLower(label)}
	if name != "" {
		body["name"] = name
	}
	if err := cl.do("POST", "/apps", body, &out); err != nil {
		return nil, err
	}
	return out.App, nil
}

func accessMode(a App) string {
	var p struct {
		Mode string `json:"mode"`
	}
	if len(a.AccessPolicy) > 0 {
		_ = json.Unmarshal(a.AccessPolicy, &p)
	}
	return orDash(p.Mode)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func (c *ctx) usage(args []string) error {
	f, pos, err := parseArgs(args, flagSpec{"days": true})
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 0, 0, "usage [--days N]"); err != nil {
		return err
	}
	days := f["days"]
	if days == "" {
		days = "1"
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var org struct {
		Limits map[string]int64 `json:"limits"`
		Usage  map[string]int64 `json:"usage"`
	}
	if err := cl.do("GET", "/org/usage", nil, &org); err != nil {
		return err
	}
	var daily struct {
		Since string           `json:"since"`
		Days  []map[string]any `json:"days"`
		Total map[string]int64 `json:"total"`
	}
	if err := cl.do("GET", "/usage/daily?days="+url.QueryEscape(days), nil, &daily); err != nil {
		return err
	}
	list, err := cl.listApps()
	if err != nil {
		return err
	}
	labels := map[string]string{}
	for _, a := range list {
		labels[a.ID] = a.Label
	}
	c.out(map[string]any{"ok": true, "limits": org.Limits, "usage": org.Usage, "since": daily.Since, "daily": daily.Days, "total": daily.Total}, func(w io.Writer) {
		l, u := org.Limits, org.Usage
		fmt.Fprintf(w, "Org limits (UTC day):\n")
		fmt.Fprintf(w, "  storage            %s of %s (active deployments + KV)\n", fmtBytes(u["storageBytes"]), fmtBytes(l["storageBytes"]))
		fmt.Fprintf(w, "  apps               %d of %d\n", u["apps"], l["maxApps"])
		fmt.Fprintf(w, "  function requests  %d of %d today\n", u["fnRequestsToday"], l["fnRequestsPerDay"])
		fmt.Fprintf(w, "  CPU per request    %d ms\n", l["cpuMsPerRequest"])
		if len(daily.Days) == 0 {
			fmt.Fprintf(w, "No traffic since %s.\n", daily.Since)
			return
		}
		fmt.Fprintf(w, "Per app since %s:\n", daily.Since)
		tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "  DAY\tAPP\tFN REQ\tSTATIC\tCPU MS\tWALL MS\tEGRESS\tSUBREQ")
		for _, d := range daily.Days {
			id, _ := d["appId"].(string)
			label := labels[id]
			if label == "" {
				label = id + " (deleted)"
			}
			num := func(k string) int64 { v, _ := d[k].(float64); return int64(v) }
			fmt.Fprintf(tw, "  %v\t%s\t%d\t%d\t%d\t%d\t%s\t%d\n", d["day"], label, num("requests"), num("staticRequests"),
				num("cpuMs"), num("wallMs"), fmtBytes(num("egressBytes")), num("subrequests"))
		}
		tw.Flush()
	})
	return nil
}

func fmtTime(ms int64) string {
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04:05")
}
