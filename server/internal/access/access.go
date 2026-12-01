// Package access is the seam for per-app access control (Cloudflare Access
// style). The data plane calls Checker.Check before serving any app request;
// the gateway that enforces allowlists replaces AllowAll.
package access

import (
	"encoding/json"
	"net/http"
)

// App is what a checker needs to decide.
type App struct {
	ID     string
	OrgID  string
	Label  string
	Policy json.RawMessage // as stored, e.g. {"mode":"public"}
}

// Checker decides whether r may reach app. When it returns false it must have
// written the response (login redirect, 403...).
type Checker interface {
	Check(w http.ResponseWriter, r *http.Request, app App) bool
}

// AllowAll lets every request through. Policies are stored but not enforced
// until the access gateway lands.
type AllowAll struct{}

func (AllowAll) Check(http.ResponseWriter, *http.Request, App) bool { return true }
