-- Connectors: credentials hoard holds for apps (API keys, OAuth tokens) and
-- the per-deployment bindings from hoard.json. Secret columns hold values
-- sealed with AES-GCM under a key derived from HOARD_SECRET (see
-- internal/connectors/secret.go); they never leave the server. None of these
-- tables feed the `changes` log: owner connections are private to a member
-- and the log is org-wide. Times are unix milliseconds.

-- OAuth apps an org admin registered with a provider (GitHub, Slack...).
-- scopes is a JSON array; options holds scopeSeparator, extra authorize
-- params and the token endpoint's client auth style.
CREATE TABLE connector_oauth_clients (
  id TEXT PRIMARY KEY,
  org_id TEXT NOT NULL,
  name TEXT NOT NULL,
  preset TEXT NOT NULL DEFAULT '',
  auth_url TEXT NOT NULL,
  token_url TEXT NOT NULL,
  base_url TEXT NOT NULL,
  scopes TEXT NOT NULL DEFAULT '[]',
  options TEXT NOT NULL DEFAULT '{}',
  client_id TEXT NOT NULL,
  client_secret TEXT NOT NULL,
  created_by TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  UNIQUE (org_id, name)
);

-- owner_id '' is an org connection (admin-managed, usable by every org app
-- that declares it); otherwise the member whose own account it is (usable
-- only by deployments that member made). config is non-secret JSON (auth
-- header style, OAuth client and scopes); secret is the sealed credential.
CREATE TABLE connections (
  id TEXT PRIMARY KEY,
  org_id TEXT NOT NULL,
  owner_id TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('secret', 'oauth2', 'mcp')),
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

-- Pending OAuth authorizations: state is stored hashed, the PKCE verifier
-- sealed. Rows are single-use and expire after 10 minutes.
CREATE TABLE connector_oauth_states (
  state_hash TEXT PRIMARY KEY,
  connection_id TEXT NOT NULL,
  user_id TEXT NOT NULL,
  verifier TEXT NOT NULL,
  return_to TEXT NOT NULL DEFAULT '',
  expires_at INTEGER NOT NULL
);

-- What a deployment's hoard.json declared, recorded at deploy time. deployer_id
-- is the member whose owner connections the deployment may use.
CREATE TABLE deployment_connectors (
  deployment_id TEXT PRIMARY KEY,
  app_id TEXT NOT NULL,
  org_id TEXT NOT NULL,
  deployer_id TEXT NOT NULL,
  public_data INTEGER NOT NULL DEFAULT 0,
  bindings TEXT NOT NULL
);

CREATE TRIGGER deployment_connectors_gc AFTER DELETE ON deployments BEGIN
  DELETE FROM deployment_connectors WHERE deployment_id = OLD.id;
END;
