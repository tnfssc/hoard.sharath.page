-- Composio connections (internal/connectors/composio.go): kind 'composio'
-- holds an org's or member's Composio project API key; calls are pinned to
-- COMPOSIO_BASE_URL. SQLite can't alter a CHECK constraint, so the table is
-- rebuilt with the same columns and its change-log triggers (0007) recreated.

CREATE TABLE connections_next (
  id TEXT PRIMARY KEY,
  org_id TEXT NOT NULL,
  owner_id TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('secret', 'oauth2', 'mcp', 'composio')),
  base_url TEXT NOT NULL,
  config TEXT NOT NULL DEFAULT '{}',
  secret TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL CHECK (status IN ('ready', 'pending', 'error')),
  last_error TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  last_used_at INTEGER,
  UNIQUE (org_id, owner_id, name)
);

INSERT INTO connections_next (id, org_id, owner_id, name, kind, base_url, config, secret, status, last_error,
  created_by, created_at, updated_at, last_used_at)
  SELECT id, org_id, owner_id, name, kind, base_url, config, secret, status, last_error, created_by, created_at,
    updated_at, last_used_at FROM connections;

DROP TRIGGER connections_ins;
DROP TRIGGER connections_upd;
DROP TRIGGER connections_del;
DROP TABLE connections;
ALTER TABLE connections_next RENAME TO connections;

CREATE TRIGGER connections_ins AFTER INSERT ON connections BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'connections', 'insert', NEW.id,
    json_object('ownerId', NEW.owner_id), NEW.updated_at);
END;
CREATE TRIGGER connections_upd AFTER UPDATE OF name, base_url, config, secret, status, last_error, updated_at
  ON connections BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'connections', 'update', NEW.id,
    json_object('ownerId', NEW.owner_id), NEW.updated_at);
END;
CREATE TRIGGER connections_del AFTER DELETE ON connections BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (OLD.org_id, 'connections', 'delete', OLD.id,
    json_object('ownerId', OLD.owner_id), OLD.updated_at);
END;
