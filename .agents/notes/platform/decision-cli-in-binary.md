---
name: decision-cli-in-binary
description: Agent decision 2026-12-02 — the deploy CLI (hoard login/deploy/put/rollback/...) lives in the server binary, validates with the server's own bundle code, stores an API key in ~/.config/hoard, and has stable exit codes and --json for agents.
---

# Deploy CLI in the server binary

**Status:** agent decision 2026-12-02, built in `server/internal/cli`, dispatched from `cmd/hoard/client.go`.

- `hoard <cmd>`: `login logout whoami validate deploy put rm rollback deployments apps access usage help`.
  `serve`, `healthcheck`, `version` stay in `main.go`. Release binaries (no runtime) are fine as the client.
- **Config:** `$HOARD_CONFIG`, else `$XDG_CONFIG_HOME/hoard/config.json`, else `~/.config/hoard/config.json`
  (also on macOS). `{url, token}`, file 0600, dir 0700. `HOARD_URL` / `HOARD_TOKEN` override it.
  `login` verifies the key with `GET /me` before saving. Token order: `--token`, piped stdin, `HOARD_TOKEN`, prompt.
- **Validation is shared, not copied:** the CLI calls `apps.PathSegments`, `apps.Hidden` and the `apps.Max*`
  limits, and mirrors `stripTopDir` / `checkBundleShape`. On top it checks what the runtime will load
  (`finding-function-imports.md`). `validate.mjs` is a port; both run `internal/cli/testdata/validate-cases.json`
  (`go test ./internal/cli`, `node --test skills/hoard-app/validate.test.mjs`, wired into `server`'s `pnpm test`).
- **deploy:** validate → pack tar.gz in memory (original paths, dirs included, so the server's top-dir strip sees
  what the validator saw) → `POST /apps/{id}/deployments`. Writes `<dir>/.hoard.json` (`{"app","url"}`); being a
  dotfile it is never deployed, and later deploys need no `--app`. `--create` creates the app; without `--app` it
  takes a random label.
- **put** checks one function's imports against `GET /apps/{id}/files`; a missing default export is only a warning
  there (helpers have none).
- **Exit codes:** 0 ok, 1 failure, 2 usage, 3 invalid bundle, 4 auth, 5 not found, 6 quota/size, 7 label taken.
  `--json` prints one document on stdout, errors as `{"ok":false,"error":{code,message,hint},"validation"?}`.
- Server error codes map to a hint (`client.go` `mapAPIError`); non-JSON responses say the URL isn't the
  control plane.
- Not built: `hoard logs` (no log API), `hoard kv` (no KV API outside functions).
