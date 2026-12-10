---
id: howto-database
title: 'Set up the database'
---

# Set up the database

Strangle keeps everything stateful in one database: runs and their history,
host records, users, tokens, secrets, SSH keys and the job queue that triggers
playbook runs. This guide creates a PostgreSQL database for Strangle; the
SQLite alternative is covered at the end.

## 1. Create the database and role

On the PostgreSQL server (as a superuser):

```sql
CREATE ROLE strangle LOGIN PASSWORD '<change-me>';
CREATE DATABASE strangle OWNER strangle;
```

The role needs `CREATE` on the database: Strangle migrates the schema at
startup (GORM for the tables, River for its queue tables).

## 2. Point `server.yml` at it

```yaml
database:
  dsn: postgres://strangle:<change-me>@127.0.0.1:5432/strangle
```

A `postgres://` or `postgresql://` DSN selects PostgreSQL; anything else
selects SQLite. The same DSN feeds both the store and the job queue — there is
only one database to configure.

## 3. Start the server

```sh
./bin/strangle-server serve -s server.yml -p project.yml
```

The schema is created and migrated automatically at startup; no manual
migration step is needed. When Strangle starts for the first time against the
database, the tables appear and the UI becomes usable.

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
