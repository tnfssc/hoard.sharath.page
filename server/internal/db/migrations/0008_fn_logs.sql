-- Function logs (server/internal/fnlogs): console output and one record per
-- invocation, per app, opt-in with apps.logs_enabled. A ring buffer: fnlogs
-- prunes each app to its newest rows and drops rows past the retention age.
-- Not on the change log (log volume must never wake sync streams); the live
-- tail is its own SSE endpoint. ids are assigned by fnlogs (monotonic in one
-- process), so the tail and history share one cursor.
CREATE TABLE fn_logs (
  id INTEGER PRIMARY KEY,
  app_id TEXT NOT NULL,
  org_id TEXT NOT NULL,
  deployment_id TEXT NOT NULL DEFAULT '',
  request_id TEXT NOT NULL DEFAULT '',
  ts INTEGER NOT NULL,
  kind TEXT NOT NULL,
  level TEXT NOT NULL,
  message TEXT NOT NULL DEFAULT '',
  method TEXT NOT NULL DEFAULT '',
  path TEXT NOT NULL DEFAULT '',
  status INTEGER NOT NULL DEFAULT 0,
  wall_ms INTEGER NOT NULL DEFAULT 0,
  outcome TEXT NOT NULL DEFAULT ''
);
CREATE INDEX fn_logs_app ON fn_logs (app_id, id);
CREATE INDEX fn_logs_ts ON fn_logs (ts);

ALTER TABLE apps ADD COLUMN logs_enabled INTEGER NOT NULL DEFAULT 0;

-- The live apps shape re-reads rows, so the trigger only needs to fire when
-- the toggle changes too.
DROP TRIGGER apps_upd;
CREATE TRIGGER apps_upd AFTER UPDATE OF label, name, access_policy, active_deployment_id, logs_enabled ON apps BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'apps', 'update', NEW.id,
    json_object('id', NEW.id, 'orgId', NEW.org_id, 'label', NEW.label, 'name', NEW.name,
      'accessPolicy', json(NEW.access_policy), 'activeDeploymentId', NEW.active_deployment_id,
      'logsEnabled', NEW.logs_enabled,
      'createdBy', NEW.created_by, 'createdAt', NEW.created_at, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
