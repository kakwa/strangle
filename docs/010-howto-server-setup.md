---
id: howto-server-setup
title: 'Set up Base Strangle Server'
---

# Set up Base Strangle Server

This guide creates the database, writes a working `server.yml` with the
parameters every Strangle deployment needs, points it at your Ansible projects
and starts the server. For the exhaustive list of keys, see the
[server.yml reference](./020-reference-server-yml.md).

## 1. Create the database and role

Strangle keeps everything stateful in one database: runs and their history,
host records, users, tokens, secrets, SSH keys and the job queue that triggers
playbook runs. On your PostgreSQL server (as a superuser):

```sql
CREATE ROLE strangle LOGIN PASSWORD '<change-me>';
CREATE DATABASE strangle OWNER strangle;
```

The role needs `CREATE` on the database: Strangle migrates the schema at
startup (GORM for the tables, River for its queue tables), so no manual
migration step is needed.

## 2. Write the server configuration

Create `server.yml` with the key settings:

```yaml
listen_addr: ':8080' # API and UI address
log_level: info # debug, info, warn or error

# Fallback cron schedule for playbooks that declare none.
schedule: '@every 15m'

# Worker processes spawned per project (concurrent runs per project).
workers: 2

# Runs, users, tokens, secrets and the job queue share this database.
# postgres:// or postgresql:// selects PostgreSQL; anything else selects
# SQLite (experimental, local/demo use only).
database:
  dsn: postgres://strangle:<change-me>@127.0.0.1:5432/strangle
  # TLS example — verify the server certificate against a CA file:
  # dsn: postgres://strangle:<change-me>@db.example.com:5432/strange?sslmode=verify-full&sslrootcert=/etc/strangle/pg-ca.pem
  # Skip certificate verification (encryption only, not recommended):
  # append ?sslmode=require to the DSN instead of sslmode=verify-full

# Required: base64 AES key (16/24/32 bytes) protecting secret values and SSH
# private keys at rest. Generate one with:
#   openssl rand -base64 32
encryption:
  key: <base64-key>

# The server exposes a web UI and REST API on listen_addr. All write access
# requires login; set up local accounts or an external identity provider
# (LDAP/OAuth2) — see the reference for details.
auth:
  local:
    enabled: true
```

The `database.dsn` value is what makes the server stateful — everything lives
there. The same DSN feeds both the store and the job queue; there is only one
database to configure. See the "Why it matters" table below if you need the
long version.

## 3. Point projects at it

Strangle does not contain Ansible itself. It runs the projects you point it at:

```yaml
projects:
  - name: site
    path: /opt/strangle/site # directory containing strangle.yml + inventory
    vars:
      environment: production
```

A minimal `strangle.yml` for that project:

```yaml
playbooks:
  - name: hypervisors
    playbook: site.yml
    inventory: inventory/hosts.yml
```

## 4. Start the server

```sh
./bin/strangle-server serve -s server.yml -p project.yml
```

The schema is created and migrated automatically at startup. When Strangle
starts for the first time against the database, the tables appear and the UI at
`http://localhost:8080` becomes usable.

## Why it matters

| Key              | Why it matters                                                                        |
| ---------------- | ------------------------------------------------------------------------------------- |
| `listen_addr`    | Where the API and UI listen; put a reverse proxy in front for TLS and authentication.  |
| `schedule`       | Cron default for playbooks that declare none; per-project `schedule` overrides it.     |
| `workers`        | Concurrent runs per project; each worker is a sandboxed process.                        |
| `database.dsn`   | Everything stateful lives here; one DSN feeds store and job queue.                      |
| `encryption.key` | Protects secret values and SSH private keys at rest; losing it means re-entering all secrets. |

## SQLite alternative

For local experiments and demos, a single file is enough — no server to
install:

```yaml
database:
  dsn: sqlite://strangle.db
```

The file is created on first start (relative paths resolve against the
directory the server was started from). The SQLite job queue is **experimental**
(River limitation): it works for local runs and demos, but use PostgreSQL for
anything production-shaped — run triggering, concurrency and retention are all
exercised against PostgreSQL in tests and in the
[demo setup](./000-demo-setup.md)'s production path.

> [!TIP]
> The sandbox keeps each worker's access tight: a worker may only read/write
> its project checkout, its private scratch and the SQLite database file
> itself (and its directory). No extra configuration is needed for SQLite.

## Next steps

- [Set up OIDC authentication](./011-howto-oidc-auth.md) — OAuth2/OIDC login
  with group-to-role mapping
- [Set up LDAP authentication](./012-howto-ldap-auth.md)
- [server.yml reference](./020-reference-server-yml.md) — all keys
- [project.yml reference](./021-reference-project-yml.md) — point Strangle at
  your Ansible projects
- [Manage secrets](./014-howto-secrets.md)
