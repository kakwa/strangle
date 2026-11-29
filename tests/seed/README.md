# Seed dataset

`tests/seed` fills a fresh database with deterministic test data through the
real `store` APIs: orgs, collections, playbooks, hosts, facts, task state and
past runs (some failed). It can also generate matching config files and three
local UI accounts with different collection access.

Always start the server with the generated config: `SyncCollections` deletes
database collections that are absent from `collection.yml`, so the default
config would erase the dataset.

## Seed

Strangle creates its own tables; SQLite needs no database server:

```sh
go run ./tests/seed \
  -dsn /tmp/strangle-seed.db \
  -config-dir /tmp/strangle-seed
```

`-config-dir` writes `server.yml`, `collection.yml` and a `collections/` tree;
the generated `server.yml` already contains the DSN. The same seed value
reproduces the same dataset. With the defaults: 3 orgs, 24 collections, 62
playbooks, 5,558 hosts, 215 past runs (59 failed) and 3 accounts.

| Login / password        | Access              |
| ----------------------- | ------------------- |
| `admin` / `admin`       | all orgs            |
| `one-org` / `one-org`   | `default`           |
| `two-orgs` / `two-orgs` | `default` and `lab` |

These are throwaway credentials. Generated schedules are `@every 87600h` (10
years) so the server does not overwrite the fixture; avoid manual triggers.

Useful flags (`go run ./tests/seed -h`):

| Flag                   | Default            | Meaning                                 |
| ---------------------- | ------------------ | --------------------------------------- |
| `-dsn`                 | `strangle-seed.db` | PostgreSQL DSN or SQLite file path      |
| `-config-dir`          | —                  | Also emit the matching YAML config tree |
| `-reset`               | `false`            | Delete an existing SQLite file first    |
| `-seed`                | `1`                | Random seed                             |
| `-orgs`                | `3`                | Number of orgs (includes `default`)     |
| `-collections-min/max` | `5` / `10`         | Collections per org                     |
| `-playbooks-min/max`   | `1` / `5`          | Playbooks per collection                |
| `-hosts-min/max`       | `5` / `1000`       | Hosts per collection                    |
| `-runs-min/max`        | `2` / `5`          | Past runs per playbook                  |
| `-failure-rate`        | `0.25`             | Chance of an extra failed run           |

Each org always gets at least one failed run.

## Run with the dataset

```sh
go run ./cmd/strangle-server serve \
  -s /tmp/strangle-seed/server.yml \
  -c /tmp/strangle-seed/collection.yml
```

Open <http://localhost:8080> and log in as `admin` / `admin` (or one of the
limited accounts to compare access). The API is under `/api/v1`; use the
embedded Swagger UI at `/api/docs` for its reference.

For PostgreSQL, create an empty database and pass its `postgres://` DSN instead.
The generator refuses a non-empty database; use `-reset` to replace a SQLite
file, or drop/recreate the PostgreSQL database.

```sh
sqlite3 /tmp/strangle-seed.db "select count(*) from runs;"
```

## Tests

```sh
go test ./tests/seed/... -count=1
```
