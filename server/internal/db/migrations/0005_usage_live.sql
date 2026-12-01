-- Live usage (server/internal/livesync `usage_daily`, `admin_apps`).
-- usage_daily is rewritten by every metering flush (every few seconds under
-- traffic); logging each write would flood the change log. Instead metering
-- bumps published_at at most once a minute per row (leading edge, then
-- trailing), and only that bump is logged. The log row is a pointer: the feed
-- re-reads the counters.
ALTER TABLE usage_daily ADD COLUMN published_at INTEGER NOT NULL DEFAULT 0;

CREATE TRIGGER usage_daily_pub AFTER UPDATE OF published_at ON usage_daily BEGIN
  INSERT INTO changes (org_id, tbl, op, row_id, row_json, at) VALUES (NEW.org_id, 'usage_daily', 'update',
    NEW.app_id || '/' || NEW.day, json_object('appId', NEW.app_id, 'day', NEW.day), NEW.published_at);
END;
