-- Password reset tokens (server/internal/api/handlers_password.go). Only the
-- SHA-256 of the token is stored; a token is single-use (used_at) and expires
-- 30 minutes after it is issued. No triggers: this table holds credentials and
-- must never enter the change log that sync streams read.
CREATE TABLE password_resets (
  token_hash TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at INTEGER
);
CREATE INDEX password_resets_user ON password_resets (user_id);
