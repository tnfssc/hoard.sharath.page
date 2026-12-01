-- Data plane: tenant apps, their immutable deployments, per-app KV and daily
-- usage. Files live on disk at DATA_DIR/apps/<app_id>/deploys/<deploy_id>/;
-- these rows are the index. Times are unix milliseconds.

-- label is the whole first DNS label of the app host (<label>.<APPS_DOMAIN>),
-- globally unique. access_policy is stored JSON, enforced by the access gateway.
-- kv_bytes is maintained by KV writes and deliberately left out of the change
-- log (it churns on every put).
CREATE TABLE apps (
  id TEXT PRIMARY KEY,
  org_id TEXT NOT NULL,
  label TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  access_policy TEXT NOT NULL DEFAULT '{"mode":"public"}',
  active_deployment_id TEXT,
  kv_bytes INTEGER NOT NULL DEFAULT 0,
  created_by TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX apps_org ON apps (org_id);

-- status: ready (files on disk, may be active) or pruned (files removed,
-- row kept as history). size/file_count describe the full file tree.
CREATE TABLE deployments (
  id TEXT PRIMARY KEY,
  app_id TEXT NOT NULL,
  org_id TEXT NOT NULL,
  created_by TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  file_count INTEGER NOT NULL,
  size INTEGER NOT NULL,
  status TEXT NOT NULL DEFAULT 'ready' CHECK (status IN ('ready', 'pruned')),
  source TEXT NOT NULL DEFAULT 'bundle' CHECK (source IN ('bundle', 'file', 'delete')),
  note TEXT NOT NULL DEFAULT ''
);
CREATE INDEX deployments_app ON deployments (app_id, created_at);

CREATE TABLE kv (
  app_id TEXT NOT NULL,
  key TEXT NOT NULL,
  value BLOB NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (app_id, key)
);

-- One row per org/app/UTC day. requests = function invocations (what the
-- daily request quota counts); static_requests are counted separately.
-- egress_bytes = response bytes sent to visitors plus bytes moved by
-- outbound subrequests.
CREATE TABLE usage_daily (
  org_id TEXT NOT NULL,
  app_id TEXT NOT NULL,
  day TEXT NOT NULL,
  requests INTEGER NOT NULL DEFAULT 0,
  static_requests INTEGER NOT NULL DEFAULT 0,
  wall_ms INTEGER NOT NULL DEFAULT 0,
  cpu_ms INTEGER NOT NULL DEFAULT 0,
  egress_bytes INTEGER NOT NULL DEFAULT 0,
  subrequests INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (org_id, app_id, day)
);
CREATE INDEX usage_daily_org_day ON usage_daily (org_id, day);

CREATE TRIGGER apps_ins AFTER INSERT ON apps BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'apps', 'insert', NEW.id,
    json_object('id', NEW.id, 'orgId', NEW.org_id, 'label', NEW.label, 'name', NEW.name,
      'accessPolicy', json(NEW.access_policy), 'activeDeploymentId', NEW.active_deployment_id,
      'createdBy', NEW.created_by, 'createdAt', NEW.created_at, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
CREATE TRIGGER apps_upd AFTER UPDATE OF label, name, access_policy, active_deployment_id ON apps BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'apps', 'update', NEW.id,
    json_object('id', NEW.id, 'orgId', NEW.org_id, 'label', NEW.label, 'name', NEW.name,
      'accessPolicy', json(NEW.access_policy), 'activeDeploymentId', NEW.active_deployment_id,
      'createdBy', NEW.created_by, 'createdAt', NEW.created_at, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
CREATE TRIGGER apps_del AFTER DELETE ON apps BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (OLD.org_id, 'apps', 'delete', OLD.id, NULL,
    OLD.updated_at);
END;

CREATE TRIGGER deployments_ins AFTER INSERT ON deployments BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'deployments', 'insert', NEW.id,
    json_object('id', NEW.id, 'appId', NEW.app_id, 'orgId', NEW.org_id, 'createdBy', NEW.created_by,
      'createdAt', NEW.created_at, 'fileCount', NEW.file_count, 'size', NEW.size, 'status', NEW.status,
      'source', NEW.source, 'note', NEW.note),
    NEW.created_at);
END;
CREATE TRIGGER deployments_upd AFTER UPDATE ON deployments BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'deployments', 'update', NEW.id,
    json_object('id', NEW.id, 'appId', NEW.app_id, 'orgId', NEW.org_id, 'createdBy', NEW.created_by,
      'createdAt', NEW.created_at, 'fileCount', NEW.file_count, 'size', NEW.size, 'status', NEW.status,
      'source', NEW.source, 'note', NEW.note),
    NEW.created_at);
END;
CREATE TRIGGER deployments_del AFTER DELETE ON deployments BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (OLD.org_id, 'deployments', 'delete', OLD.id, NULL,
    OLD.created_at);
END;
