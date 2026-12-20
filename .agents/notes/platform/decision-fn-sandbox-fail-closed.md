---
name: decision-fn-sandbox-fail-closed
description: Agent decision 2026-12-02 — functions refuse to run when the Landlock network sandbox can't be applied (FN_SANDBOX=required default); FN_SANDBOX=optional restores the old warn-and-run behaviour. Verified in Docker, incl. a seccomp profile that blocks Landlock.
---

# Functions fail closed without the network sandbox

**Status:** agent decision 2026-12-02, built in `server/internal/edge` (`launch`, `startLocked`) and
`config.FnSandboxRequired`. Open-questions #62.

- Before: when Landlock network rules were unavailable (kernel < 6.7, Landlock disabled, seccomp blocking the
  syscalls) edge-runtime started unconfined with a log warning. Without Landlock, `node:net`-style raw sockets
  and anything the prelude misses can reach loopback, the LAN and cloud metadata; the egress proxy only covers
  `fetch`.
- Now `FN_SANDBOX=required` (default): the runtime is not started; function calls get `503
  functions_unavailable` naming the reason and `FN_SANDBOX=optional`; the refusal is logged once. It doesn't count
  as a crash, so the message isn't replaced by the restart backoff. `FN_SANDBOX=optional` = old behaviour.
- Non-Linux (`EDGE_RUNTIME_BIN` on macOS) needs `optional` too.
- Cost: Debian 12 (6.1) and Ubuntu 22.04 (5.15) stock kernels can't run functions without the opt-out.
- Verified 2026-12-02: Docker 29 default seccomp allows Landlock (`landlock=true` in the image). With a seccomp
  profile returning ENOSYS for `landlock_*`: `required` → 503 with the message, `optional` → 200 and a warning.
