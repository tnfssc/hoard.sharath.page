---
name: connectors-console
description: How the console connectors UI works (2026-12-02) — pages and who sees what, which mutations are optimistic, the OAuth Connect round trip, the app binding status endpoint and how it refreshes; verified in a real browser.
---

# Connectors in the console

**Status:** built 2026-12-02, verified in a browser (see "Verified").
**Code:** `apps/console/src/routes/app/{connectors,account}.tsx`, `apps/console/src/components/connectors/`,
`apps/console/src/components/apps/app-connectors.tsx`, `apps/console/src/lib/connectors.ts`,
`server/internal/connectors/app_status.go`.

## Screens

- **Connectors** (sidebar, Organization): org connections, OAuth apps, and (admins only) "Members'
  connections". Members see org connections and OAuth apps read-only.
- **Account → My connections** (user menu): owner connections of the active org. Members create these.
- **App page → Connectors:** the active deployment's `hoard.json` bindings and whether each resolves.
- Row actions follow `connectors-ownership.md`: managers test, connect/reconnect, replace the secret; admins
  may also delete members' connections. The server enforces the same rules.

## Data and mutations

- Lists are the `connections` and `oauth_clients` collections (`decision-connectors-live-shapes.md`).
- Optimistic: deleting a connection or OAuth app.
- Request/response: creating a secret connection (the secret goes up once; the dialog then shows only the
  `hoard.json` snippet), replacing a secret, registering/editing an OAuth app. Each waits for its txid.
- Test: `POST …/test` with method + path; the dialog shows status and timing, never the body.
- Presets come from `GET /connectors/presets` (also the callback URL shown with a copy button).

## OAuth Connect

1. Create an `oauth2` connection with `returnTo` = the current path (or `POST …/authorize` for an existing one).
2. `window.location.assign(authorizeUrl)`.
3. The callback redirects to `returnTo?connection&status&error`; the route's `validateSearch` parses it, a
   toast reports it once and the query is replaced away.

## App binding status

`GET /apps/{id}/connectors` resolves each binding with the runtime's `resolve` (ownership, departed deployer,
status) and adds an app-wide `public_data_not_acknowledged`. The console query key includes the app's
`activeDeploymentId`, `accessPolicy` and every visible connection's `id:status:updatedAt`, so deploys, policy
edits and connection changes refetch it. Another member's owner connection isn't visible to non-admins, so its
changes show on refetch (focus) only.

## Gotchas

- Long dialogs (custom OAuth provider) need `max-h-[calc(100dvh-2rem)] overflow-y-auto` on `DialogContent`, or
  the submit button sits below the viewport. Stock component, class at the call site.
- A create dialog whose trigger lives in an empty state unmounts when the first row arrives (the empty state is
  replaced), losing the "saved" step. Create buttons live in the section header.

## Verified (2026-12-02)

`-tags edgeruntime` binary, `CONNECTORS_ALLOW_PRIVATE=1`, a node fake upstream + fake OAuth provider on
loopback, agent-browser: create org secret connection (validation, saved step) → owner connection with a custom
header → test (200, upstream saw the credential) → org default policy "Org members" → app created via API got
it → deploy with `hoard.json` (org, owner, and a binding whose connection was then deleted in the UI) → app page
shows two resolving, one `connection_missing`; recreating it flips the row live → function call through
`env.CONNECTORS.demo` returns upstream data → Signed-in apps lists the session → sign out → empty → register a
custom OAuth app → Connect from My connections → provider round trip → "Connected owner:fakehub" → test 200.
The feed never carried secret values.
