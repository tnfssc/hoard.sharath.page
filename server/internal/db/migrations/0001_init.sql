-- Core control-plane schema. Plain SQLite so tursogo and modernc.org/sqlite
-- both run it. Times are unix milliseconds. Emails are stored lowercased.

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

-- NULL column = use the platform default from env.
CREATE TABLE org_quotas (
  org_id TEXT PRIMARY KEY,
  storage_bytes INTEGER,
  max_apps INTEGER,
  fn_requests_per_day INTEGER,
  cpu_ms_per_request INTEGER,
  updated_at INTEGER NOT NULL,
  updated_by TEXT
);

-- Counters the data plane will maintain. Zero until apps/storage exist.
CREATE TABLE org_usage (
  org_id TEXT PRIMARY KEY,
  storage_bytes INTEGER NOT NULL DEFAULT 0,
  apps INTEGER NOT NULL DEFAULT 0,
  fn_requests_today INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL
);

-- Append-only, org-scoped change log for the live sync feed. Filled by
-- triggers so every write path is caught. Writes are serialized by the
-- store, so seq order equals commit order. row_json lists columns
-- explicitly: secrets (password and key hashes) never enter the log.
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

CREATE TRIGGER orgs_ins AFTER INSERT ON orgs BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.id, 'orgs', 'insert', NEW.id,
    json_object('id', NEW.id, 'slug', NEW.slug, 'name', NEW.name, 'createdAt', NEW.created_at, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
CREATE TRIGGER orgs_upd AFTER UPDATE ON orgs BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.id, 'orgs', 'update', NEW.id,
    json_object('id', NEW.id, 'slug', NEW.slug, 'name', NEW.name, 'createdAt', NEW.created_at, 'updatedAt', NEW.updated_at),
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
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (OLD.org_id, 'members', 'delete', OLD.id, NULL,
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
    json_object('orgId', NEW.org_id, 'storageBytes', NEW.storage_bytes, 'maxApps', NEW.max_apps,
      'fnRequestsPerDay', NEW.fn_requests_per_day, 'cpuMsPerRequest', NEW.cpu_ms_per_request, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
CREATE TRIGGER org_quotas_upd AFTER UPDATE ON org_quotas BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'org_quotas', 'update', NEW.org_id,
    json_object('orgId', NEW.org_id, 'storageBytes', NEW.storage_bytes, 'maxApps', NEW.max_apps,
      'fnRequestsPerDay', NEW.fn_requests_per_day, 'cpuMsPerRequest', NEW.cpu_ms_per_request, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
