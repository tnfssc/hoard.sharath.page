---
name: apps-console
description: How the console Apps UI and admin apps list work (2026-12-02) — live shapes used, which mutations are optimistic, client-side bundle checks, usage charts, and what is not built.
---

# Apps UI (console + admin)

**Status:** built 2026-12-02, verified in a real browser (see "Verified").
**Code:** `apps/console/src/routes/app/{apps.index,apps.$appId,index}.tsx`, `apps/console/src/components/apps/`,
`apps/console/src/lib/{apps,bundle-input,hoard}.ts`, `apps/admin/src/routes/apps.tsx`,
`packages/sdk/src/{bundle,client,types}.ts`, `server/internal/livesync/shapes_apps.go`.

## Data

| Collection (console) | Shape         | Notes                                                                 |
| -------------------- | ------------- | --------------------------------------------------------------------- |
| `apps`               | `apps`        | `AppRow`: app + `url`, `activeDeployment` summary, `today` counters    |
| `deployments`        | `deployments` | ready deployments only; pruning sends a delete; active = app's pointer |
| `usageDaily`         | `usage_daily` | key `<appId>/<day>`, last 31 UTC days, throttled (`decision-live-usage-throttle.md`) |
| admin `apps`         | `admin_apps`  | every org's `AppRow`; joined with `admin_orgs` client-side              |

`GET /config` gained `appUrlTemplate` (`http://{label}.{org}.<APPS_DOMAIN>[:port]/`, or `{label}--{org}` with
`HOSTNAME_SCHEME=flat`; "" when hosting is off) so the create dialog and org creation can show the hostname before
the app exists (`appHost` in `apps/console/src/lib/apps.ts` fills in the active org's slug). URLs in shape rows and
REST come from `config.Config.AppURL` (`decision-nested-org-hostnames.md`).

## Mutations

- Optimistic on the `apps` collection (`onUpdate` diffs the row): rollback/activate (`activeDeploymentId`),
  access policy, rename; delete via `onDelete`. Refusals roll back with a toast.
- Request/response: create (server may pick a random label; waits for the txid, then opens the detail page),
  deploy (server builds the deployment; waits for the txid on `deployments`).
- Roles follow the server: delete and access policy are org-admin only (UI hides delete, disables the policy
  form for members); deploy/rollback for any member.

## Upload

- Drop zone takes one `.zip`/`.tar.gz`/`.tgz` or a folder; buttons for archive and folder pickers
  (`webkitdirectory`). Folders are packed to tar.gz in the browser (`packTarGz`, `CompressionStream`).
- `analyzeBundle` mirrors `server/internal/apps/bundle.go` (limits, unsafe paths, links, hidden files, top-dir
  strip) plus the function rules from the skill (default export, no imports). Errors block Deploy; warnings
  don't. The server re-checks everything.

## Usage charts

Small multiples (requests, CPU ms, egress; never a shared or dual axis), 14 UTC days, single series each so no
legend; columns ≤ 24 px, 2 px gaps, 4 px rounded tops, focusable with tooltips, plus a "Show as table" view.
Requests = function + static (tooltip splits them). CPU lands when a worker ends
(`dataplane-metering.md`), so it lags requests. The overview shows the same charts for all apps.

Account page with app sessions, org default policy and the app's connector bindings: `access-console.md`,
`connectors-console.md`.

## Logs tab

`/app/apps/<id>/logs` (route file `apps.$appId_.logs.tsx`, un-nested so both pages share the `AppTabs` bar):
logs toggle (optimistic on the `apps` row), live tail over `GET /apps/{id}/logs?follow=1` (EventSource, 200-line
backlog, applied once per frame, newest first by time), pause (keeps the stream, holds new lines), level filter
(remounts the tail), outcome badges on request rows, delete. Not a sync shape on purpose (`function-logs.md`).

## Not built

- Rename in the UI (the collection handler supports it), file browser / single-file edits, KV viewer.

## Verified (2026-12-02)

Binary with `-tags edgeruntime` on a temp `DATA_DIR`, agent-browser session: sign up → org → create app (label
validation, hostname preview) → bad bundle shows errors and warnings → upload v1 → app host serves page and
function → v2 deployed with curl + API key appears live as Active → Roll back in UI (host serves v1) →
allowlist policy saved (host 302s to authorize) → policy set back via API shows live → traffic shows in charts
and tooltips → app created via API appears in the list live → delete via danger zone → admin apps list.
