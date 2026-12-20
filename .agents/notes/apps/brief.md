---
name: apps-brief
description: User's ask (2026-12-01) for hoard to serve vibe-coded apps — static HTML plus per-route backend functions in a sandbox, no build step, hot replace.
---

# Brief: HTML + functions on hoard

From the user's voice note on 2026-12-01. Nothing is built yet.

## Wanted

- Vibe-code an app and run it right away. Front end is plain HTML. Hoard already serves HTML; add APIs.
- Backend: one directory of routes. Each route is one file with `export default` a handler, like Vercel
  functions, but running on the user's own machine.
- Lazy: nothing preloaded. On request, start an isolate, read the file from disk, run it.
- No compile step for the user.
- Hot replace like PHP: change a file, and the next request runs the new file.
- Pack front end and backend into one portable bundle. A lone HTML file can't hold a backend, so pick a
  format.
- Backend runs in a sandboxed isolate so it "doesn't do weird shit". workerd or Bun are both OK.
- Keep it simple. No big machinery.
- Easy deploy: someone copies a prompt from the README into their coding agent. The agent sets up the service
  on its machine. Agents then write the app's JS into that directory.

## Dropped for now

A bot setup ("claw"-style agent that runs routines for itself and talks to the user) on the user's existing
OpenCode subscription, using the OpenCode SDK, with a free model for testing. The user said to forget the bot
part for now.

Also dropped: starting a separate new repo. The user moved the work into this repo.
