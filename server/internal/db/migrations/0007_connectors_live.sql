-- Live connections and OAuth clients (server/internal/livesync `connections`,
-- `oauth_clients`). The log holds pointers only: the feed re-reads each row
-- through the shape's loader, which never selects a secret column and applies
-- the REST visibility rule (org connections + your own; admins see all). So
-- owner connections can feed the org-wide log after all: row_json carries
-- just the owner id, which routing uses to skip other members' rows.
-- last_used_at is not logged (it changes on calls, at most once a minute).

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

CREATE TRIGGER connector_oauth_clients_ins AFTER INSERT ON connector_oauth_clients BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'connector_oauth_clients', 'insert',
    NEW.id, NULL, NEW.updated_at);
END;
CREATE TRIGGER connector_oauth_clients_upd AFTER UPDATE ON connector_oauth_clients BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'connector_oauth_clients', 'update',
    NEW.id, NULL, NEW.updated_at);
END;
CREATE TRIGGER connector_oauth_clients_del AFTER DELETE ON connector_oauth_clients BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (OLD.org_id, 'connector_oauth_clients', 'delete',
    OLD.id, NULL, OLD.updated_at);
END;
