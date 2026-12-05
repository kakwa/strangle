# Shared test SSH key

A hardcoded Ed25519 keypair used by the demo/test setups against the four
simulated nodes in `../docker-compose.yml`:

- `id_ed25519` — the private key (PEM, `OPENSSH PRIVATE KEY` format). This is
  what gets loaded into strangle's `ssh_keys` table.
- `id_ed25519.pub` / `authorized_keys` — the public key; bind-mounted to
  `/home/abc/.ssh/authorized_keys` inside every node container.
- `load-keys.sqlite.sql` — loads the key (and the demo internal secrets) into
  a **SQLite** database, for the default server config.
- `load-keys.postgres.sql` — the same for a **PostgreSQL** database.
- `load.sh` — convenience loader for the SQLite path: reads the private key
  from `id_ed25519`, splices it into the SQL and executes it against the DB
  file in `STRANGLE_SQLITE_DSN`.

## Loading

The scripts insert one `ssh_keys` row **per project** (keys are scoped by
`(project_id, name)`), resolved by project name, plus one internal secret per
project. Run them **after the server has started once** with the project
config, so the `projects` rows exist. No server restart is needed afterwards:
workers read DB keys on every dial.

```sh
# SQLite (default config/server.yml)
STRANGLE_SQLITE_DSN=/tmp/strangle-demo.db ./load.sh

# PostgreSQL
psql 'postgres://postgres@127.0.0.1:5432/postgres' -f load-keys.postgres.sql
```

Both scripts are idempotent (`ON CONFLICT ... DO NOTHING`), so re-running them
after a restart is safe.
