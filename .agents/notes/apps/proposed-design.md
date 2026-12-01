---
name: apps-proposed-design
description: Unapproved design sketch (2026-12-01) for hoard apps — bundle upload, URL layout, Go-supervised workerd. Not decided by the user.
---

# Proposed design (not approved)

Drafted by the agent before the user paused the work. Treat every point as open.

- **Bundle:** a zip or tar.gz of an app dir. If all entries share one top-level dir, strip it. Skip
  dotfiles and `__MACOSX`. Reject `..`, absolute paths and symlinks.
- **Storage:** `DATA_DIR/apps/<tenant>/<id>/{meta.json,files/}`. This sits outside the file store, so the
  workerd disk service can be rooted at `DATA_DIR/apps` without exposing `tenants.json`. Apps expire on the
  tenant TTL. The janitor sweeps them, and tenant deletion removes them.
- **Upload (tenant JWT):**
  - `PUT /t/<tenant>/apps` creates an app.
  - `PUT /t/<tenant>/apps/<id>` replaces the whole bundle, keeping the same URL.
  - `PUT /t/<tenant>/apps/<id>/files/<path>` hot-replaces one file.
  - `DELETE /t/<tenant>/apps/<id>` deletes the app.
- **Serving:** `/t/<tenant>/a/<id>/…`. A path under `api/` runs `files/api/<p>.js` or
  `files/api/<p>/index.js`, with any method. Everything else is static, with `index.html` for dirs and
  `Cache-Control: no-cache`. The `api/` source is never served statically. Apps live under a sub-path, so
  their HTML must use relative URLs (`fetch("api/x")`).
- **Runtime:** Go starts workerd lazily as a child process, with an embedded supervisor JS and capnp config.
  It reverse-proxies to workerd and passes internal headers: script path, version and public URL. Go strips
  any client-sent copies of those headers. `ResponseHeaderTimeout` plus a health probe triggers SIGKILL and
  restart. `WORKERD_BIN` and `FUNCTION_TIMEOUT` go in env. The handler is `export default fn` or
  `{ fetch }`, with `nodejs_compat`, `env: {}`, and outbound to the public internet only.
- **Image:** add workerd to the Docker image (distroless `cc` base, image grows by about 160 MB). Go release
  binaries need workerd installed separately.
- **Agent onboarding:** a README prompt plus a `skills/hoard-app/SKILL.md`.

## Open questions for the user

- Is this hosted bundles on hoard, a local "agent writes into a live dir" mode, or both?
- Should apps get storage (e.g. a KV the supervisor scopes to each app)? Dashboards usually need data.
- Should functions reach the public internet, or have no network?
- All apps share hoard's origin, so they can read each other's localStorage and call each other's APIs. Is
  that OK, or should each app get its own subdomain?
- Is an experimental workerd feature, plus a bigger image, acceptable?
