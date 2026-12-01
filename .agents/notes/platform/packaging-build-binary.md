---
name: packaging-build-binary
description: Verified 2026-12-02 — scripts/build-binary.sh produces dist/hoard-<os>-<arch> (panels + edge-runtime on linux), CGO_ENABLED=0, sizes, and how the artifact is e2e-tested (HOARD_BIN).
---

# Release binary build

**Status:** built and verified 2026-12-02. **Code:** `scripts/build-binary.sh`, `scripts/e2e-dataplane.sh`.

- One command: `scripts/build-binary.sh [linux/amd64 linux/arm64 darwin/arm64]` (default: host). Builds panels
  (skip with `SKIP_PANELS=1`), `embed-panels.mjs`, then per target: linux runs `fetch-edge-runtime.sh <arch>` and
  builds `-tags edgeruntime`; darwin builds plain (functions 503 with a "functions need Linux" message).
- Version: `HOARD_VERSION`, else `git describe --tags --always --dirty`, into `main.version`.
- **`CGO_ENABLED=0` for every target.** Cross-compiles from any host; tursogo goes through purego's fakecgo,
  which never showed the thread-exit crash (`db-shutdown-crash.md`), and purego is pinned ≥ v0.11 anyway. The
  binary still needs the glibc loader (purego), so glibc ≥ 2.34 hosts only.
- Sizes (`-s -w`, 2026-12-02): linux/amd64 70 MB, linux/arm64 70 MB, darwin/arm64 32 MB.
- Verified: `HOARD_BIN=dist/hoard-linux-amd64 scripts/e2e-dataplane.sh` passes all 19 checks, including panels
  served, functions, KV, CPU kill, SSRF and clean SIGTERM. Also ran from an empty dir with no env (data in
  `./data`) and under a hardened systemd unit (user manager: ProtectSystem=strict, RestrictNamespaces,
  PrivateDevices, ...; `landlock=true`). `DynamicUser=` was not tried (needs root).
- `HOARD_BIN` / `HOARD_IMAGE` in the e2e skip its own build and also assert both panels are embedded.
