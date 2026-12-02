-- hoard's own OAuth2 broker is gone (OAuth accounts live in Composio now:
-- .agents/notes/platform/decision-composio-connectors.md). oauth2 connections
-- can't be used or refreshed any more, so they are deleted; the delete
-- trigger logs each one, so live clients drop them. Old change-log rows for
-- connector_oauth_clients belong to no shape and age out with retention.

DELETE FROM connections WHERE kind = 'oauth2';

DROP TRIGGER connector_oauth_clients_ins;
DROP TRIGGER connector_oauth_clients_upd;
DROP TRIGGER connector_oauth_clients_del;
DROP TABLE connector_oauth_clients;
DROP TABLE connector_oauth_states;
