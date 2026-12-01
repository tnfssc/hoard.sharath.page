-- Access gateway: per-app browser sessions and per-org default policies.
-- Times are unix milliseconds.

-- One row per signed-in browser per app host. token_hash is the SHA-256 of
-- the cookie value; the token itself is never stored. id is a public handle
-- for listing and revoking. No change-log triggers: these are per-user, not
-- per-org, and hold secrets' hashes.
CREATE TABLE app_sessions (
  id TEXT PRIMARY KEY,
  token_hash TEXT NOT NULL UNIQUE,
  user_id TEXT NOT NULL,
  app_id TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  ip TEXT NOT NULL DEFAULT '',
  user_agent TEXT NOT NULL DEFAULT ''
);
CREATE INDEX app_sessions_user ON app_sessions (user_id);
CREATE INDEX app_sessions_app ON app_sessions (app_id);

-- Policy new apps of the org start with. No row = {"mode":"public"}.
CREATE TABLE org_access_policies (
  org_id TEXT PRIMARY KEY,
  policy TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  updated_by TEXT NOT NULL
);

CREATE TRIGGER org_access_policies_ins AFTER INSERT ON org_access_policies BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'org_access_policies', 'insert',
    NEW.org_id, json_object('orgId', NEW.org_id, 'policy', json(NEW.policy), 'updatedAt', NEW.updated_at,
      'updatedBy', NEW.updated_by),
    NEW.updated_at);
END;
CREATE TRIGGER org_access_policies_upd AFTER UPDATE ON org_access_policies BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'org_access_policies', 'update',
    NEW.org_id, json_object('orgId', NEW.org_id, 'policy', json(NEW.policy), 'updatedAt', NEW.updated_at,
      'updatedBy', NEW.updated_by),
    NEW.updated_at);
END;
