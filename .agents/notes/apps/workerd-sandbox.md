---
name: workerd-sandbox
description: Verified 2026-12-01 — workerd's dynamic Worker Loader can run per-route files lazily in sandboxed isolates; open-source workerd does not enforce CPU limits.
---

# workerd as the function sandbox

Tested with workerd `1.20261129.1` (npm `workerd`) on 2026-12-01. The throwaway prototype is in
`.tmp/wd/` (`sup.js`, `config.capnp`, `apps/demo/api/*.js`).

## Works

- A supervisor worker with a `workerLoader` binding reads a route file through a `disk` service. It runs
  that file in a new isolate with `env.LOADER.get(key, () => ({ mainModule, modules, globalOutbound, env }))`.
  Keying on `path@version` (e.g. mtime) gives hot replace: a changed file makes a new isolate on the next
  request.
- The Worker Loader is experimental. workerd refuses it without `serve --experimental`.
- A `network` service with `allow = ["public"], deny = ["private", "local"]` blocks loopback and
  `169.254.169.254`. Public HTTPS works only after adding `tlsOptions = (trustBrowserCas = true)`.
- The dynamic isolate sees only the bindings passed in `env`. With `env: {}` it has no disk access.
- `workerd serve --socket-fd http=<fd>` accepts an inherited listener, so a parent process can own the port.
- Linux x64 binary is about 157 MB and needs only glibc. Release assets
  `workerd-linux-{64,arm64}.gz` exist on GitHub.

## Doesn't work

- `limits: { cpuMs }` in the loader code isn't enforced. `while (true) {}` hangs the whole workerd process.
  Every later request hangs too.
- A wedged workerd ignores SIGTERM. Only SIGKILL stops it.

So whatever hosts workerd needs a watchdog. Example: on a response timeout, probe a health path the
supervisor answers itself. If the probe fails too, SIGKILL workerd and restart it. Memory isn't capped
either. A container memory limit would cover that.

## Bun

Bun has no permission model or sandbox. A Bun worker can read and write disk and reach the network. That
fails the "doesn't do weird shit" requirement.
