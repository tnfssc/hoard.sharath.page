---
name: connectors-manifest
description: Agent decision 2026-12-02 — hoard.json connectors schema, allow/readOnly semantics, publicData checked at deploy and per call, "public" = any policy mode except an explicit non-public one, hoard.json never served, apps OnDeploy hook.
---

# hoard.json connectors

**Status:** agent decision, built 2026-12-02 (`server/internal/connectors/manifest.go`, `apps.OnDeploy`).

- **Where:** `hoard.json` at the bundle root.
  - Connectors own `connectors` and `publicData`; other top-level keys are ignored, so other features can share
    the file.
  - Binding objects reject unknown keys, to catch typos.
  - Limits: 64 KB, 32 bindings, 100 rules per binding.
  - `apps.Private` hides `/hoard.json` from static serving. The file still deploys and is listed by
    `GET /apps/{id}/files`.
- **Deploy hook:** `apps.Service.OnDeploy` runs inside the deploy transaction, after the storage check and
  before the deployment row is inserted.
  - It runs for bundle, file put and file delete; not for rollback.
  - An `*apps.UserError` aborts the deploy with a 400.
  - Connectors write one `deployment_connectors` row per deployment that declares connectors. A trigger on
    `deployments` delete removes it.
- **Refs:** `org:<slug>` and `owner:<slug>`. `viewer:` gets an error pointing at `"as": "viewer"`.
- **`as`:** `"app"` | `"viewer"`, composio connections only (checked at deploy against the connection's kind,
  and per call: `connection_kind_mismatch` if the connection was replaced by another kind). Picks Composio's
  `user_id` (`decision-composio-connectors.md`).
- **Allow rules:** `"METHOD /path"`, with method `*` allowed.
  - A path matches on segment boundaries; a trailing `*` makes it a raw prefix.
  - `GET` covers `HEAD`.
  - No rules: everything is allowed, subject to `readOnly`.
- **`readOnly`:** `GET`/`HEAD`, plus calls matching a rule that names their exact method. `*` rules don't
  count. This lets `"POST /graphql"` work for Linear while other writes stay blocked. Mutations inside GraphQL
  aren't detected (open question 31).
- **`publicData`:** an app counts as public when `access_policy.mode` is `public`, empty, or the JSON is
  invalid. Any other mode counts as protected, which depends on the Access agent's modes.
  - Required at deploy (`public_data_required`).
  - Re-checked on every call (`public_data_not_acknowledged`), so flipping a protected app to public stops
    its connector calls.
