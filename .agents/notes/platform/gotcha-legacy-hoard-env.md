---
name: gotcha-legacy-hoard-env
description: Verified 2026-12-02 — the old file host's HOARD_URL/HOARD_TOKEN exports (JWT token) collide with the new CLI's env overrides; the CLI detects a non-hrd_ HOARD_TOKEN and says so.
---

# Old HOARD_URL / HOARD_TOKEN shadow `hoard login`

**Status:** found 2026-12-02 running the hoard-app skill as an agent in the user's shell; handled in
`server/internal/cli/config.go`.

- The legacy file host (`legacy/go`, hoard-upload skill) uses `HOARD_URL`, `HOARD_TENANT`, `HOARD_TOKEN`, and its
  tokens are JWTs. The user's shell still exports them.
- The new CLI also reads `HOARD_URL`/`HOARD_TOKEN` (override the stored login). First run: every command went to
  the old host and failed with a 404.
- Agents' shells re-run the profile on every command, so `unset` in one call doesn't stick (a trial agent hit this
  twice). Hence the CLI handles it itself.
- Now:
  - a `HOARD_TOKEN` not starting with `hrd_` makes the CLI ignore **both** `HOARD_URL` and `HOARD_TOKEN` when a
    login is stored (one `note:` line on stderr), and fail with exit 4 naming the old host when none is;
  - connection or auth errors mention `HOARD_URL=...` when it overrides a stored login;
  - `login` prefers a piped token over `HOARD_TOKEN` and warns when the env would shadow the new login;
  - the skill has agents check `env | grep HOARD_` before logging in.
- Renaming the new variables would avoid the clash entirely (open-questions #55).
