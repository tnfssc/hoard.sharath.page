---
name: platform-brief
description: User's voice-note brief (2026-12-01 night) for rewriting hoard into a self-hostable mini Workers + Pages + Access platform; supersedes the Go apps work.
---

# Brief: rewrite hoard into a platform

From the user's voice notes, late 2026-12-01. They went to sleep and asked the agent to research, experiment
and build a working prototype autonomously, recording questions instead of asking.

## Wanted

- **Full rewrite** into a proper application. Copy file structure, auth approach and conventions from
  `~/Code/zevium` (TanStack Start monorepo), but adapted.
- **Single binary** is the preferred distribution (user, later the same night); a Docker image just wraps
  it. Anyone can deploy on any machine, state in a data dir/volume. First priority.
- **Cloudflare Tunnel** is the user's own deployment: everything (wildcards, subdomains, sync) must work
  behind cloudflared, i.e. plain HTTP at the box with TLS at Cloudflare's edge.
- **Data:** TanStack DB with a real sync engine (live sync, no state-invalidation bugs) on **Turso** run
  locally. (Speech-to-text said "Taro"; user confirmed Turso.)
- **Auth + accounts:** user account management in an **admin panel**; a **client panel** where clients deploy
  apps, HTML and other files. Admin sets individual quotas.
- **Functions:** very light server-side code with limits as aggressive as Cloudflare's free plan.
- **Pricing later:** plans/limits, billing by how much functions use — needs usage metering. Secondary.
- **Domains:** each org gets a wildcard (`*.org.base`); each site gets its own hostname, custom slug or random.
  Static files and functions on the same hostname. TLS via Let's Encrypt or whatever works.
- **Per-app auth like Cloudflare Access:** each org/app can have allowlists.
- **Logs** for those who want them.
- **Connectors:** like Claude Artifacts pulling from the user's Slack/Gmail/Linear. Unclear whose connector an
  app uses (owner's vs visitor's). Research open-source Artifacts alternatives.

The user's own framing: "rebuilding Cloudflare Workers + Access in a Docker container — it's fine."

## Superseded

The Go `sharath/hoard-apps` branch (bundle upload, workerd runtime, per-app KV, hoard-app skill) is the
prototype this grows out of. The quota/unify agent's work was abandoned unfinished; quotas move to the rewrite.
