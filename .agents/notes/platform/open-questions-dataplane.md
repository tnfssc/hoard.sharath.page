---
name: open-questions-dataplane
description: Data-plane questions for the user (2026-12-02 night), each with the default the agent built; append to open-questions.md when merging (that file is untracked in the main checkout).
---

# Open questions from the data-plane build

Continue the numbering of `open-questions.md` when merging.

- **Labels are global, no org suffix.**
  - #4 suggested `<app>-<org>` labels. As built, the user picks any free label (or gets a random one), and
    labels are unique across the instance.
  - Default: no suffix. Enforce `-<org-slug>` to avoid squatting between orgs?
- **Per-org memory and wall limits.**
  - `org_quotas` only has `cpu_ms_per_request`. Memory (`FN_MEMORY_MB`, 128) and wall time (`FN_WALL_TIMEOUT`,
    30 s) are platform-wide env settings.
  - Default: platform-wide. Add quota columns and admin UI for them?
- **Storage quota counts the active deployment + KV**, not the rollback history (10 kept per app).
  - Default as built. Charge history instead?
- **Bare IP hosts reach the control plane; unknown hostnames 404.**
  - Default as built. Make IP access opt-in?
- **`node:*` and npm imports in functions don't boot.** The runtime tries to fetch `@types/node` through the
  egress proxy, which refuses it.
  - Default: functions are standalone modules (matches the hoard-app skill). Allow npm via a vetted registry
    path later?
- **Per-invocation subrequest cap** (Cloudflare free: 50) isn't enforced; subrequests are only counted per day.
  - Default: count only. Add a cap?
- **Who can do what.**
  - Members: create apps, deploy, edit files, roll back.
  - Admins only: delete apps, set access policies.
  - Default as built. Restrict deploys to admins?
- **No embedded runtime → 503.** A plain `go build` (no `-tags edgeruntime`) serves static sites only. Release
  and Docker builds must run `scripts/fetch-edge-runtime.sh` first.
  - Default: tag-gated embed so `go test` works on a fresh clone without Docker.
