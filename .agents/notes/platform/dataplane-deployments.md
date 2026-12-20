---
name: dataplane-deployments
description: Agent decision 2026-12-02 — immutable deployment trees on disk, hardlink clones for single-file edits, rollback by pointer, 10 kept deployments, storage quota charges active deployment + KV only.
---

# Deployments

**Status:** agent decision 2026-12-02, built in `server/internal/apps`.

- Layout under `DATA_DIR/apps/<app_id>/`:
  - `deploys/<dep_id>/`: immutable file tree
  - `deploys/.staging-*`: being built
  - `entries/<dep_id>/`: generated function entry modules, outside the served tree
  - `tmp/`: upload spools
- A bundle (zip or tar.gz) becomes a new deployment, activated in the same DB transaction that records it.
  - Size limits: ≤100 MB body, ≤256 MB extracted, ≤5000 files.
  - Legacy rules apply: the shared top dir is stripped; `..`, absolute paths, links and devices are refused;
    dotfiles and `__MACOSX` are dropped.
- `PUT/DELETE /apps/{id}/files/{path}` clone the active tree with **hardlinks** (copy fallback), apply the one
  change by rename, and activate the result. Files are never modified in place, so hardlinks are safe and old
  deployments stay intact.
- Rollback sets `apps.active_deployment_id`. By default it goes to the ready deployment just before the active
  one.
- Pruning keeps the newest 10 ready deployments besides the active one. Pruned rows stay (`status='pruned'`) but
  can't be activated.
- **Storage quota charges the active deployment's size + KV bytes.**
  - `org_usage.storage_bytes` is recomputed in each deploy, rollback and delete transaction; KV writes adjust it
    incrementally.
  - Rollback history is bounded by pruning instead of being charged, so redeploying a big app doesn't need 2×
    quota. Worst-case disk use is about 11× quota.
- A per-app Go mutex serializes deploy, file edit, rollback and delete for one app. `created_at` is forced
  strictly increasing per app, so "previous deployment" is exact.
- Any org member can create, deploy, edit files and roll back. Deleting an app or setting its access policy
  needs org admin.
- `apps` and `deployments` write to the `changes` log via triggers (`0002_dataplane.sql`). `apps.kv_bytes`
  churn is excluded (`AFTER UPDATE OF label, name, access_policy, active_deployment_id`).
