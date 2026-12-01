package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// access shows or sets an app's access policy (PUT /apps/{id}/access). The
// gateway enforces it; see docs/access.md for the modes.
func (c *ctx) access(args []string) error {
	f, pos, err := parseArgs(args, flagSpec{"emails": true, "org-members": false})
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 1, 2, "access <app> [public|org|allowlist] [--emails a@x.com,@x.org] [--org-members]"); err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	a, err := cl.mustApp(pos[0])
	if err != nil {
		return err
	}
	if len(pos) == 1 {
		if len(f) > 0 {
			return usageErr("give a mode (public, org or allowlist) to change the policy")
		}
		c.out(map[string]any{"ok": true, "app": a.Label, "accessPolicy": a.AccessPolicy}, func(w io.Writer) {
			fmt.Fprintf(w, "%s: %s\n", a.Label, string(a.AccessPolicy))
		})
		return nil
	}
	policy := map[string]any{"mode": pos[1]}
	if pos[1] == "allowlist" {
		var emails []string
		for _, e := range strings.Split(f["emails"], ",") {
			if e = strings.TrimSpace(e); e != "" {
				emails = append(emails, e)
			}
		}
		if len(emails) == 0 && f["org-members"] != "true" {
			return usageErr("allowlist needs --emails a@x.com,@x.org and/or --org-members")
		}
		policy["emails"] = emails
		if f["org-members"] == "true" {
			policy["orgMembers"] = true
		}
	} else if len(f) > 0 {
		return usageErr("--emails and --org-members only apply to allowlist")
	}
	var out struct {
		AccessPolicy json.RawMessage `json:"accessPolicy"`
	}
	if err := cl.do("PUT", "/apps/"+a.ID+"/access", policy, &out); err != nil {
		return err
	}
	c.out(map[string]any{"ok": true, "app": a.Label, "accessPolicy": out.AccessPolicy, "url": a.URL}, func(w io.Writer) {
		fmt.Fprintf(w, "%s access: %s\n", a.Label, string(out.AccessPolicy))
	})
	return nil
}
