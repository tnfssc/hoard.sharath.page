-- App hosts are nested per org: <label>.<org-slug>.<APPS_DOMAIN>
-- (.agents/notes/platform/decision-nested-org-hostnames.md). label is unique
-- inside its org instead of instance-wide. SQLite can't drop a column UNIQUE,
-- so the table is rebuilt; DROP TABLE takes the triggers with it, so they are
-- recreated as 0002/0008 left them.
CREATE TABLE apps_new (
  id TEXT PRIMARY KEY,
  org_id TEXT NOT NULL,
  label TEXT NOT NULL,
  name TEXT NOT NULL,
  access_policy TEXT NOT NULL DEFAULT '{"mode":"public"}',
  active_deployment_id TEXT,
  kv_bytes INTEGER NOT NULL DEFAULT 0,
  created_by TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  logs_enabled INTEGER NOT NULL DEFAULT 0
);
INSERT INTO apps_new (id, org_id, label, name, access_policy, active_deployment_id, kv_bytes, created_by,
    created_at, updated_at, logs_enabled)
  SELECT id, org_id, label, name, access_policy, active_deployment_id, kv_bytes, created_by,
    created_at, updated_at, logs_enabled FROM apps;
DROP TABLE apps;
ALTER TABLE apps_new RENAME TO apps;
CREATE UNIQUE INDEX apps_org_label ON apps (org_id, label);

CREATE TRIGGER apps_ins AFTER INSERT ON apps BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'apps', 'insert', NEW.id,
    json_object('id', NEW.id, 'orgId', NEW.org_id, 'label', NEW.label, 'name', NEW.name,
      'accessPolicy', json(NEW.access_policy), 'activeDeploymentId', NEW.active_deployment_id,
      'createdBy', NEW.created_by, 'createdAt', NEW.created_at, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
CREATE TRIGGER apps_upd AFTER UPDATE OF label, name, access_policy, active_deployment_id, logs_enabled ON apps BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'apps', 'update', NEW.id,
    json_object('id', NEW.id, 'orgId', NEW.org_id, 'label', NEW.label, 'name', NEW.name,
      'accessPolicy', json(NEW.access_policy), 'activeDeploymentId', NEW.active_deployment_id,
      'logsEnabled', NEW.logs_enabled,
      'createdBy', NEW.created_by, 'createdAt', NEW.created_at, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
CREATE TRIGGER apps_del AFTER DELETE ON apps BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (OLD.org_id, 'apps', 'delete', OLD.id, NULL,
    OLD.updated_at);
END;
