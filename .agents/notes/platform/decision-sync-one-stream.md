---
name: decision-sync-one-stream
description: Agent decision 2026-12-02 — one multiplexed SSE stream per sync client (browser tab) instead of one per collection, after HTTP/1.1's six-connections-per-host limit stalled a mutation in a real browser.
---

# One SSE stream per tab

**Agent decision, 2026-12-02** (open question 21). Finding from the two-browser check.

With one `EventSource` per collection, the console held 6+ streams to one host over plain HTTP/1.1 (local,
direct deployments). Chrome allows 6 connections per host, so the invite `POST` queued until a stream closed:
"Creating link…" hung. Behind Cloudflare (HTTP/2) it would have worked, which is why tests didn't catch it.

Now `GET /sync?live=1&s=shape:offset:scope&...` carries every shape of a client; `StreamMux` reconnects when
collections join or leave (20 ms debounce) and gives `up-to-date` only to feeds in the open connection
(a feed that joined later has a different start offset). Single-shape `GET /sync/{shape}?live=1` remains
for CLIs and tests. Still one stream per tab: more than ~5 tabs on one HTTP/1.1 host would starve again
(a SharedWorker or HTTP/2/TLS would fix that).
