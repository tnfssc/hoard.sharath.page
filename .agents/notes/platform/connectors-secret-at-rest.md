---
name: connectors-secret-at-rest
description: Agent decision 2026-12-02 — HOARD_SECRET / DATA_DIR/hoard.secret loading rule shared with Access, HKDF + AES-GCM sealing of connector secrets bound to row and field, what happens when the secret changes.
---

# Connector secrets at rest

**Status:** agent decision, built 2026-12-02 (`server/internal/connectors/secret.go`).

- **Server secret:** `HOARD_SECRET` (at least 16 chars) if set. Otherwise `DATA_DIR/hoard.secret`:
  - If missing, hoard creates it with `O_EXCL`, mode 0600, holding 32 random bytes as hex.
  - If it already exists (the Access agent's code may create it first), it is read as is, trimmed.
  - The value is opaque bytes fed only to HKDF, so any format works.
  - Implemented in `connectors.LoadSecret`. Merge with Access's loader into one helper once both land.
- **Key:** `HKDF-SHA256(secret, info "hoard connectors v1")` → AES-256-GCM. Stored as
  `v1:` + base64(nonce‖ciphertext).
- **Binding:** the additional data is `"hoard/connectors\0<row id>\0<field>"`, so a sealed value only opens
  for its own row and column. The fields are:
  - `connections.secret`: credential JSON (token, or access/refresh token + expiry)
  - `connector_oauth_clients.client_secret`
  - `connector_oauth_states.verifier`: the PKCE verifier
- **Secret changed:** opening fails with `ErrUnseal`.
  - Calls return `connection_unreadable`, telling the owner to update the secret or reconnect.
  - OAuth clients need their secret re-entered.
  - There is no key rotation or re-encryption command yet.
- **Sync:** connector tables feed the change log as pointers only (never a secret column); the shapes apply the
  REST visibility rule (`decision-connectors-live-shapes.md`).
- **Process isolation:** the edge-runtime process can't read `DATA_DIR/hoard.secret`, because user workers'
  `allow_read` is only their app dir. The token never crosses into a worker.
