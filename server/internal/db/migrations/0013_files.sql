-- Standalone file hosting: per-org uploaded files (videos, photos, reports,
-- artifacts) with optional TTL expiry and unguessable public links.
-- Blobs live on disk at DATA_DIR/files/blobs/<id>; these rows are the index.
-- Times are unix milliseconds. expires_at NULL means never expires.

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

-- Per-org default TTL override for new file uploads ("" inherits server default,
-- "never" disables expiry by default, or a duration like "24h", "3d", "7d").
ALTER TABLE orgs ADD COLUMN default_file_ttl TEXT NOT NULL DEFAULT '';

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
