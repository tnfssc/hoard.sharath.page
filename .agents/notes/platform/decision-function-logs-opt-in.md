---
name: decision-function-logs-opt-in
description: Agent decision 2026-12-02 — function logs are a per-app toggle, off by default, all-or-nothing; query strings dropped; 4 KB / 100 lines per request; ring of 10k entries or 3 days per app, not charged to storage; any member toggles, reads and clears.
---

# Function logs: opt-in per app, bounded ring

**Status:** agent decision 2026-12-02 (open-questions #57–61), built in `server/internal/fnlogs`
(`function-logs.md`). The user asked for "specific logs if somebody wants those".

| Choice | Decision | Why |
|---|---|---|
| Default | `apps.logs_enabled = 0` for every app, old and new | "if somebody wants those": nothing about visitors is stored unless an org member asks |
| Granularity | One toggle covers console lines and request records, errors included | One rule to explain; "errors always on" would store visitor paths and messages without anyone opting in |
| Query strings | Dropped from request records | Tokens and emails live there; the path is enough to find the function |
| Headers, bodies | Never | Same; functions can print what they need |
| Message cap | 4 KB, cut with `… [truncated]` | Stack traces fit; a dumped object doesn't flood |
| Lines per request | 100 (+ notice); 100/min/app outside requests | A loop can't fill the ring in one request |
| Retention | Newest 10,000 entries and ≤ 3 days per app | Ring, so the worst case per app is bounded (~40 MB at 4 KB lines, typically < 2 MB) |
| Quota | Not counted against org storage | The ring bounds it; charging would make a debug toggle eat deploy space |
| Who | Any org member toggles, reads, clears (like deploy) | Members can already deploy code that prints anything |
| Toggle off | Stops recording, keeps stored lines until they age out | Turning logs off to stop noise shouldn't destroy what you were reading; explicit delete exists |

Rejected: counting logs in `usage_daily`/storage (noise for a debug feature); a separate SQLite file (one more
file to back up; the ring keeps the main DB small); per-level toggles (more UI for little gain).
