---
name: verification
description: How the foundation was verified end to end on 2026-12-02 (binary from empty dir, docker compose, agent-browser click-through) and how to repeat it.
---

# End-to-end verification

**Status:** finding 2026-12-02.

## Done

1. `pnpm typecheck && pnpm lint && pnpm test && pnpm build` green (Go tests run the API flow on both drivers).
2. `dist/hoard` copied to an empty `.tmp/run-bin/`, `PORT=3917 ./hoard`: creates `data/hoard.db`, migrates,
   serves console, admin, `/healthz`.
3. agent-browser (sessions `hoard-plat-*`): landing → sign-up (first user, sees "Admin panel") → create org
   (slug auto-derived) → overview usage → members → invite (link shown) → second browser session opens link,
   signs up pre-filled, lands in the org as member, `/admin` shows "Not authorized" → admin sets quota (512 MiB,
   3 apps; reflected in list and in the member's `/org/usage`) → bans the member (their session is gone) →
   API key created in UI, used with curl (`/org/usage` 200, `/admin/stats` 403), cookie POST without CSRF 403.
4. `docker compose -p hoard-plat-a532 up --build` with `HOARD_PORT=3918`: container healthy, curl sign-up →
   platform admin → create org → `/admin/stats` → `/admin/` 200; browser sign-in redirect to `/admin/orgs`.
5. `pnpm dev`: Go :3000 proxies both Vite servers; HMR connects through :3000.

## Live sync (2026-12-02)

Binary on a temp `DATA_DIR`, random port, agent-browser sessions `hsync-*`, no reloads between steps:

1. A (org admin, members page) invites B → B signs up from the link in another browser → A's members list
   gains B and the pending invite disappears live.
2. A makes B admin → B's members page shows the admin badge and the "Invite member" button appears.
3. B creates an API key → A sees it; A revokes it (optimistic) → gone in both.
4. A sets a quota in `/admin/orgs` → B's overview shows `0 / 3` apps live.
5. B creates a second org and switches orgs in-SPA → members list shows only that org's members.
6. Fresh sign-up: no console errors. First run found HTTP/1.1 connection starvation
   (`decision-sync-one-stream.md`).

## Repeat

```bash
pnpm build && mkdir -p .tmp/run && cp dist/hoard .tmp/run/ && (cd .tmp/run && PORT=3917 ./hoard)
agent-browser --session hoard-e2e open http://localhost:3917/sign-up
```

Use unique session names and compose project names; close sessions and `docker compose down -v` afterwards.
