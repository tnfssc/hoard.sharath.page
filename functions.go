package main

import "net/http"

// FunctionCall is one request routed to an app's backend function.
type FunctionCall struct {
	Tenant string
	AppID  string
	// Script is the route file relative to the apps root, slash-separated:
	// "<tenant>/<id>/files/api/hello.js".
	Script string
	// Version changes whenever the script file changes (mtime+size), so the
	// runtime loads a fresh isolate for edited files.
	Version string
	// PublicURL is the absolute URL the client requested, used as req.url
	// inside the function.
	PublicURL string
}

// FunctionRunner executes app functions. The workerd runtime implements it;
// tests use a fake.
type FunctionRunner interface {
	ServeFunction(w http.ResponseWriter, r *http.Request, fn FunctionCall)
}
