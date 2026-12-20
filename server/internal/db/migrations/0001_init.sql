-- Hoard schema. Plain SQLite so modernc.org/sqlite and tursogo both run it.
-- Times are unix milliseconds. Emails are stored lowercased.

CREATE TABLE users (
  id TEXT PRIMARY KEY,
  email TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  password_hash TEXT NOT NULL,
  platform_admin INTEGER NOT NULL DEFAULT 0,
  banned_at INTEGER,
  ban_reason TEXT,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE orgs (
  id TEXT PRIMARY KEY,
  slug TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  default_file_ttl TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE members (
  id TEXT PRIMARY KEY,
  org_id TEXT NOT NULL,
  user_id TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('admin', 'member')),
  created_at INTEGER NOT NULL,
  UNIQUE (org_id, user_id)
);
CREATE INDEX members_user ON members (user_id);

-- id is the SHA-256 of the cookie token; the token itself is never stored.
CREATE TABLE sessions (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  active_org_id TEXT,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  ip TEXT NOT NULL DEFAULT '',
  user_agent TEXT NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user ON sessions (user_id);

-- Single-use password reset tokens (SHA-256 of token). No sync triggers.
CREATE TABLE password_resets (
  token_hash TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at INTEGER
);
CREATE INDEX password_resets_user ON password_resets (user_id);

-- id doubles as the invite link secret (128 random bits).
CREATE TABLE invitations (
  id TEXT PRIMARY KEY,
  org_id TEXT NOT NULL,
  email TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('admin', 'member')),
  inviter_id TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'accepted', 'revoked')),
  accepted_by TEXT,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE INDEX invitations_org ON invitations (org_id);

CREATE TABLE api_keys (
  id TEXT PRIMARY KEY,
  org_id TEXT NOT NULL,
  user_id TEXT NOT NULL,
  name TEXT NOT NULL,
  prefix TEXT NOT NULL,
  key_hash TEXT NOT NULL UNIQUE,
  created_at INTEGER NOT NULL,
  last_used_at INTEGER,
  revoked_at INTEGER
);
CREATE INDEX api_keys_org ON api_keys (org_id);

-- NULL storage_bytes = use the platform default from env.
CREATE TABLE org_quotas (
  org_id TEXT PRIMARY KEY,
  storage_bytes INTEGER,
  updated_at INTEGER NOT NULL,
  updated_by TEXT
);

CREATE TABLE org_usage (
  org_id TEXT PRIMARY KEY,
  storage_bytes INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL
);

-- Blobs live on disk at DATA_DIR/files/blobs/<id>; expires_at NULL = never.
CREATE TABLE files (
  id TEXT PRIMARY KEY,
  org_id TEXT NOT NULL,
  uploaded_by TEXT NOT NULL,
  filename TEXT NOT NULL,
  content_type TEXT NOT NULL,
  size INTEGER NOT NULL,
  sha256 TEXT NOT NULL DEFAULT '',
  expires_at INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX files_org_created ON files (org_id, created_at DESC);
CREATE INDEX files_expires ON files (expires_at);

-- Append-only, org-scoped change log for the live sync feed. Secrets
-- (password and key hashes) never enter the log.
CREATE TABLE changes (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  org_id TEXT NOT NULL,
  tbl TEXT NOT NULL,
  op TEXT NOT NULL,
  row_id TEXT NOT NULL,
  row_json TEXT,
  at INTEGER NOT NULL
);
CREATE INDEX changes_org_tbl_seq ON changes (org_id, tbl, seq);

CREATE TABLE sync_checkpoints (
  at INTEGER PRIMARY KEY,
  seq INTEGER NOT NULL
);
CREATE TABLE sync_state (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  compacted_through INTEGER NOT NULL
);
INSERT INTO sync_state (id, compacted_through) VALUES (1, 0);

CREATE TRIGGER users_ins AFTER INSERT ON users BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES ('', 'users', 'insert', NEW.id,
    json_object('id', NEW.id, 'email', NEW.email, 'name', NEW.name, 'platformAdmin', NEW.platform_admin,
      'bannedAt', NEW.banned_at, 'createdAt', NEW.created_at),
    NEW.updated_at);
END;
CREATE TRIGGER users_upd AFTER UPDATE OF email, name, platform_admin, banned_at, ban_reason ON users BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES ('', 'users', 'update', NEW.id,
    json_object('id', NEW.id, 'email', NEW.email, 'name', NEW.name, 'platformAdmin', NEW.platform_admin,
      'bannedAt', NEW.banned_at, 'createdAt', NEW.created_at),
    NEW.updated_at);
END;

CREATE TRIGGER orgs_ins AFTER INSERT ON orgs BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.id, 'orgs', 'insert', NEW.id,
    json_object('id', NEW.id, 'slug', NEW.slug, 'name', NEW.name, 'defaultFileTtl', NEW.default_file_ttl,
      'createdAt', NEW.created_at, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
CREATE TRIGGER orgs_upd AFTER UPDATE ON orgs BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.id, 'orgs', 'update', NEW.id,
    json_object('id', NEW.id, 'slug', NEW.slug, 'name', NEW.name, 'defaultFileTtl', NEW.default_file_ttl,
      'createdAt', NEW.created_at, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;

CREATE TRIGGER members_ins AFTER INSERT ON members BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'members', 'insert', NEW.id,
    json_object('id', NEW.id, 'orgId', NEW.org_id, 'userId', NEW.user_id, 'role', NEW.role, 'createdAt', NEW.created_at),
    NEW.created_at);
END;
CREATE TRIGGER members_upd AFTER UPDATE ON members BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'members', 'update', NEW.id,
    json_object('id', NEW.id, 'orgId', NEW.org_id, 'userId', NEW.user_id, 'role', NEW.role, 'createdAt', NEW.created_at),
    NEW.created_at);
END;
CREATE TRIGGER members_del AFTER DELETE ON members BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (OLD.org_id, 'members', 'delete', OLD.id,
    json_object('id', OLD.id, 'orgId', OLD.org_id, 'userId', OLD.user_id, 'role', OLD.role, 'createdAt', OLD.created_at),
    OLD.created_at);
END;

CREATE TRIGGER invitations_ins AFTER INSERT ON invitations BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'invitations', 'insert', NEW.id,
    json_object('id', NEW.id, 'orgId', NEW.org_id, 'email', NEW.email, 'role', NEW.role, 'status', NEW.status,
      'inviterId', NEW.inviter_id, 'createdAt', NEW.created_at, 'expiresAt', NEW.expires_at),
    NEW.created_at);
END;
CREATE TRIGGER invitations_upd AFTER UPDATE ON invitations BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'invitations', 'update', NEW.id,
    json_object('id', NEW.id, 'orgId', NEW.org_id, 'email', NEW.email, 'role', NEW.role, 'status', NEW.status,
      'inviterId', NEW.inviter_id, 'createdAt', NEW.created_at, 'expiresAt', NEW.expires_at),
    NEW.created_at);
END;

CREATE TRIGGER api_keys_ins AFTER INSERT ON api_keys BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'api_keys', 'insert', NEW.id,
    json_object('id', NEW.id, 'orgId', NEW.org_id, 'userId', NEW.user_id, 'name', NEW.name, 'prefix', NEW.prefix,
      'createdAt', NEW.created_at, 'lastUsedAt', NEW.last_used_at, 'revokedAt', NEW.revoked_at),
    NEW.created_at);
END;
-- last_used_at churns on every API call; only log revocations and renames.
CREATE TRIGGER api_keys_upd AFTER UPDATE OF name, revoked_at ON api_keys BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'api_keys', 'update', NEW.id,
    json_object('id', NEW.id, 'orgId', NEW.org_id, 'userId', NEW.user_id, 'name', NEW.name, 'prefix', NEW.prefix,
      'createdAt', NEW.created_at, 'lastUsedAt', NEW.last_used_at, 'revokedAt', NEW.revoked_at),
    NEW.created_at);
END;

CREATE TRIGGER org_quotas_ins AFTER INSERT ON org_quotas BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'org_quotas', 'insert', NEW.org_id,
    json_object('orgId', NEW.org_id, 'storageBytes', NEW.storage_bytes, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
CREATE TRIGGER org_quotas_upd AFTER UPDATE ON org_quotas BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'org_quotas', 'update', NEW.org_id,
    json_object('orgId', NEW.org_id, 'storageBytes', NEW.storage_bytes, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;

CREATE TRIGGER org_usage_ins AFTER INSERT ON org_usage BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'org_usage', 'insert', NEW.org_id,
    json_object('orgId', NEW.org_id, 'storageBytes', NEW.storage_bytes, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
CREATE TRIGGER org_usage_upd AFTER UPDATE OF storage_bytes ON org_usage
WHEN OLD.storage_bytes IS NOT NEW.storage_bytes BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'org_usage', 'update', NEW.org_id,
    json_object('orgId', NEW.org_id, 'storageBytes', NEW.storage_bytes, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;

CREATE TRIGGER files_ins AFTER INSERT ON files BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'files', 'insert', NEW.id,
    json_object('id', NEW.id, 'orgId', NEW.org_id, 'uploadedBy', NEW.uploaded_by, 'filename', NEW.filename,
      'contentType', NEW.content_type, 'size', NEW.size, 'sha256', NEW.sha256,
      'expiresAt', NEW.expires_at, 'createdAt', NEW.created_at, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
CREATE TRIGGER files_upd AFTER UPDATE OF filename, expires_at ON files BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'files', 'update', NEW.id,
    json_object('id', NEW.id, 'orgId', NEW.org_id, 'uploadedBy', NEW.uploaded_by, 'filename', NEW.filename,
      'contentType', NEW.content_type, 'size', NEW.size, 'sha256', NEW.sha256,
      'expiresAt', NEW.expires_at, 'createdAt', NEW.created_at, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
CREATE TRIGGER files_del AFTER DELETE ON files BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (OLD.org_id, 'files', 'delete', OLD.id, NULL,
    OLD.updated_at);
END;
