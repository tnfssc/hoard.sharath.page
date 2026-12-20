package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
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
			hint: "create one in the console (API keys page); pass with --token, HOARD_TOKEN, or stdin"}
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
	c.out(map[string]any{"ok": true, "url": base, "email": me.User.Email, "org": me.ActiveOrg, "config": p}, func(w io.Writer) {
		fmt.Fprintf(w, "Logged in to %s as %s (org %s). Saved to %s\n", base, me.User.Email, org, p)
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
		fmt.Fprintf(w, "Removed %s.\n", p)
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
		org := ""
		if me.ActiveOrg != nil {
			org = fmt.Sprintf(" (%s, %s)", me.ActiveOrg.Name, me.ActiveOrg.Role)
		}
		fmt.Fprintf(w, "%s%s on %s\n", me.User.Email, org, cl.base)
	})
	return nil
}
