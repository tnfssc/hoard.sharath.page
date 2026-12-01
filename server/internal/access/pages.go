package access

import (
	"html/template"
	"net/http"
)

// Pages are tiny server-rendered HTML: no scripts, inline styles only, so the
// CSP can forbid everything else. They render on both app and control hosts.

type link struct {
	Label string
	Href  string
}

type form struct {
	Action string
	Next   string
	Label  string
}

type pageData struct {
	Title string
	Body  string
	Link  *link
	Form  *form
}

var pageTmpl = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex"><title>{{.Title}} · hoard</title>
<style>
:root{color-scheme:light dark;font-family:system-ui,sans-serif}
body{margin:0;min-height:100vh;display:grid;place-items:center;background:Canvas;color:CanvasText}
main{max-width:28rem;padding:2rem;border:1px solid color-mix(in srgb,CanvasText 15%,transparent);border-radius:.75rem}
h1{font-size:1.25rem;margin:0 0 .75rem}p{line-height:1.5;margin:0 0 1rem;opacity:.85}
a,button{font:inherit;display:inline-block;padding:.5rem .9rem;border-radius:.5rem;border:1px solid color-mix(in srgb,CanvasText 25%,transparent);background:none;color:inherit;text-decoration:none;cursor:pointer}
form{display:inline;margin-right:.5rem}
</style></head><body><main>
<h1>{{.Title}}</h1>{{if .Body}}<p>{{.Body}}</p>{{end}}
{{with .Form}}<form method="post" action="{{.Action}}"><input type="hidden" name="next" value="{{.Next}}"><button type="submit">{{.Label}}</button></form>{{end}}
{{with .Link}}<a href="{{.Href}}">{{.Label}}</a>{{end}}
</main></body></html>
`))

func render(w http.ResponseWriter, status int, d pageData) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_ = pageTmpl.Execute(w, d)
}

func page(w http.ResponseWriter, status int, title, body string, l *link) {
	render(w, status, pageData{Title: title, Body: body, Link: l})
}

func denyPage(w http.ResponseWriter, host, email, authorizeURL string) {
	render(w, http.StatusForbidden, pageData{
		Title: "You don't have access",
		Body:  "You're signed in as " + email + ", which isn't allowed to open " + host + ". Ask the app's owners for access, or use another account.",
		Form:  &form{Action: SignOutPath, Next: authorizeURL, Label: "Sign in as someone else"},
	})
}

func signedOutPage(w http.ResponseWriter, app, email string) {
	render(w, http.StatusOK, pageData{
		Title: "Signed out of " + app,
		Body:  "You're still signed in to hoard as " + email + ", so opening the app again signs you back in. Sign out of hoard to end every app session.",
		Form:  &form{Action: SignOutPath, Label: "Sign out of hoard"},
		Link:  &link{"Back to hoard", "/"},
	})
}
