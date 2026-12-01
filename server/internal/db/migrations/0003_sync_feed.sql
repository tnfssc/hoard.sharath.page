-- Live sync feed (server/internal/livesync). The feed treats `changes` as a
-- list of row pointers: it re-reads the current row for every logged key, so
-- row_json is informational except where a shape needs it to route a change
-- (members.userId, also on delete).

-- Deletes keep the old row so user-scoped shapes (my_orgs, admin_users) know
-- whose membership went away.
DROP TRIGGER members_del;
CREATE TRIGGER members_del AFTER DELETE ON members BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (OLD.org_id, 'members', 'delete', OLD.id,
    json_object('id', OLD.id, 'orgId', OLD.org_id, 'userId', OLD.user_id, 'role', OLD.role, 'createdAt', OLD.created_at),
    OLD.created_at);
END;

-- Users are platform-scoped: org_id '' never matches an org filter, so only
-- user and platform-admin shapes see them. password_hash never enters the log.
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

-- Usage counters. fn_requests_today is left out on purpose: it would change
-- on every function call and wake every stream; the live view refreshes it
-- with the other counters or on refetch.
CREATE TRIGGER org_usage_ins AFTER INSERT ON org_usage BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'org_usage', 'insert', NEW.org_id,
    json_object('orgId', NEW.org_id, 'storageBytes', NEW.storage_bytes, 'apps', NEW.apps, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;
CREATE TRIGGER org_usage_upd AFTER UPDATE OF storage_bytes, apps ON org_usage
WHEN OLD.storage_bytes IS NOT NEW.storage_bytes OR OLD.apps IS NOT NEW.apps BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'org_usage', 'update', NEW.org_id,
    json_object('orgId', NEW.org_id, 'storageBytes', NEW.storage_bytes, 'apps', NEW.apps, 'updatedAt', NEW.updated_at),
    NEW.updated_at);
END;

-- Retention. `at` on change rows is the row's own timestamp, not the commit
-- time, so age is tracked with checkpoints: each compaction run records the
-- log head, and later runs drop everything up to the newest checkpoint older
-- than the retention window. Clients behind `compacted_through` must refetch.
CREATE TABLE sync_checkpoints (
  at INTEGER PRIMARY KEY,
  seq INTEGER NOT NULL
);
CREATE TABLE sync_state (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  compacted_through INTEGER NOT NULL
);
INSERT INTO sync_state (id, compacted_through) VALUES (1, 0);
