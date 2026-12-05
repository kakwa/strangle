-- Load the shared test SSH key and the demo internal secret into the
-- SQLite database of the default server configuration (config/server.yml,
-- database.dsn).
--
-- Run this AFTER the server has started once with the stack-multi and
-- stack-single projects in config/project.yml, so the projects exist:
-- the project IDs are resolved by name. Keys and secrets are per-project
-- rows, so each project gets its own copy of the key.
--
-- Idempotent: re-running it (for example after a restart) does not
-- duplicate rows. No server restart is needed afterwards; workers read
-- database keys on every dial.
--
-- docker-compose/ssh/load.sh runs the same statements with the private
-- key spliced in from id_ed25519; this file carries the same key
-- hardcoded, so it can also be applied directly:
--
--   sqlite3 /tmp/strangle-demo.db < load-keys.sqlite.sql

-- One row per project: the shared Ed25519 private key (docker-compose/ssh/
-- id_ed25519). The matching public key is mounted into the nodes'
-- /home/abc/.ssh/authorized_keys by the compose file.
INSERT INTO ssh_keys (project_id, name, private_key, passphrase, created_at)
SELECT
  p.id,
  'deploy',
  '-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACAOzKGgF1TOoh/r7lkfYA2LJ+nYePTreprzJ5djj2MxQAAAAJDxujvb8bo7
2wAAAAtzc2gtZWQyNTUxOQAAACAOzKGgF1TOoh/r7lkfYA2LJ+nYePTreprzJ5djj2MxQA
AAAEDR78iDBtOrt0UeHOo3SJq7N4J6j3al/LdQzNXf+Zmh/w7MoaAXVM6iH+vuWR9gDYsn
6dh49Ot6mvMnl2OPYzFAAAAADXN0cmFuZ2xlLXRlc3Q=
-----END OPENSSH PRIVATE KEY-----',
  '',
  datetime('now')
FROM projects p
WHERE p.name IN ('stack-multi', 'stack-single')
ON CONFLICT (project_id, name) DO NOTHING;

-- The internal secret declared by the stack-multi `apply` playbook
-- (secrets: [marker_secret] in tests/stack-multi/strangle.yml).
INSERT INTO secrets (project_id, name, type, path, value, created_at, updated_at)
SELECT
  p.id,
  'marker_secret',
  'internal',
  '',
  'demo-secret-value',
  datetime('now'),
  datetime('now')
FROM projects p
WHERE p.name = 'stack-multi'
ON CONFLICT (project_id, name) DO NOTHING;
