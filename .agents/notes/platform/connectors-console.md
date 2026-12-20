---
name: connectors-console
description: How the console connectors UI works (2026-12-02) — pages and who sees what, which mutations are optimistic, API key vs Composio connections, the app binding status endpoint and how it refreshes; verified in a real browser.
---

# Connectors in the console

**Status:** built 2026-12-02, verified in a browser (see "Verified"). OAuth apps and the OAuth Connect round
trip were removed the same day (`decision-composio-connectors.md`).
**Code:** `apps/console/src/routes/app/{connectors,account}.tsx`, `apps/console/src/components/connectors/`,
`apps/console/src/components/apps/app-connectors.tsx`, `apps/console/src/lib/connectors.ts`,
`server/internal/connectors/app_status.go`.

## Screens

- **Connectors** (sidebar, Organization): org connections and (admins only) "Members' connections". Members
  see org connections read-only.
- **Account → My connections** (user menu): owner connections of the active org. Members create these.
- **New connection** dialog: "API key or token" (base URL + how to send it) or "Composio" (only the project
  key; the saved step adds a hint about `"as": "viewer"`).
- **App page → Connectors:** the active deployment's `hoard.json` bindings, their identity (`as the app` /
  `as each visitor`) and whether each resolves.
- Row actions follow `connectors-ownership.md`: managers test and replace the secret (both kinds); admins may
  also delete members' connections. The server enforces the same rules.

## Data and mutations

- The list is the `connections` collection (`decision-connectors-live-shapes.md`).
- Optimistic: deleting a connection.
- Request/response: creating a connection (the secret goes up once; the dialog then shows only the `hoard.json`
  snippet) and replacing a secret. Each waits for its txid.
- Test: `POST …/test` with method + path; the dialog shows status and timing, never the body. Composio
  connections default to `GET /auth_configs?limit=1` (Composio's API root is a 404).

## App binding status

`GET /apps/{id}/connectors` resolves each binding with the runtime's `resolve` (ownership, departed deployer,
kind/`as` mismatch) and adds an app-wide `public_data_not_acknowledged`. The console query key includes the
app's `activeDeploymentId`, `accessPolicy` and every visible connection's `id:status:updatedAt`, so deploys,
policy edits and connection changes refetch it. Another member's owner connection isn't visible to non-admins,
so its changes show on refetch (focus) only.

## Gotchas

- Long dialogs need `max-h-[calc(100dvh-2rem)] overflow-y-auto` on `DialogContent`, or the submit button sits
  below the viewport. Stock component, class at the call site.
- A create dialog whose trigger lives in an empty state unmounts when the first row arrives (the empty state is
  replaced), losing the "saved" step. Create buttons live in the section header.

## Verified (2026-12-02)

`-tags edgeruntime` binary, `CONNECTORS_ALLOW_PRIVATE=1`, a node fake upstream on loopback, agent-browser:
create org secret connection (validation, saved step) → owner connection with a custom header → test (200,
upstream saw the credential) → org default policy "Org members" → app created via API got it → deploy with
`hoard.json` (org, owner, and a binding whose connection was then deleted in the UI) → app page shows two
resolving, one `connection_missing`; recreating it flips the row live → function call through
`env.CONNECTORS.demo` returns upstream data → Signed-in apps lists the session → sign out → empty. The feed
never carried secret values. The Composio dialog is covered by typecheck and the API e2e
(`scripts/e2e-connectors.sh`), not yet by a browser pass.
