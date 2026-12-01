# Configuration

Configuration is file-only: three YAML kinds, no environment variables.

```sh
strangle-server serve [-s config/server.yml] [-c config/collection.yml]
```

| Flag   | File             | Default                   |
| ------ | ---------------- | ------------------------- |
| `-s`   | process settings | `./config/server.yml`     |
| `-c`   | target list      | `./config/collection.yml` |

Decoding is strict: unknown keys and the old flat `strangle.yml` format are
rejected.

## server.yml

| Key                               | Default      | Meaning                                                                                                                                     |
| --------------------------------- | ------------ | ------------------------------------------------------------------------------------------------------------------------------------------- |
| `listen_addr`                     | `:8080`      | HTTP address for the API and UI                                                                                                             |
| `log_level`                       | `info`       | `debug`, `info`, `warn`, `error` (JSON logs on stderr)                                                                                      |
| `river_logs.level`                | `warn`       | River client/migrator logs only: `debug`, `info`, `warn`, `error` (`warning` accepted)                                                     |
| `database_logs.level`             | `warn`       | The store's GORM SQL statements: `debug` logs every query, `warn` and above log errors and slow queries (`warning` accepted)                |
| `schedule`                        | `@every 15m` | Fallback cron schedule for jobs without one ([robfig/cron v3](https://github.com/robfig/cron))                                              |
| `workers`                         | `1`          | Worker processes; one embedded interpreter each, so this is the run concurrency                                                             |
| `database.dsn`                    | —            | `postgres://` selects PostgreSQL, anything else SQLite. Accounts, history and the River queue use it; River's SQLite driver is experimental |
| `auth_disable`                    | `false`      | Force UI authentication off even when accounts exist                                                                                        |
| `auth.token`                      | —            | Static hook-only token (`Bearer` or `X-Strangle-Token`)                                                                                     |
| `auth.cli_token`                  | —            | User token used by the CLI; override with `--token`                                                                                         |
| `sandbox.enabled`                 | `false`      | Landlock isolation, one worker set per collection                                                                                           |
| `retention.interval`              | `1h`         | Prune cadence when `max_age`/`max_count` is set                                                                                             |
| `retention.max_age` / `max_count` | —            | Delete finished runs older than the duration / beyond the newest N per collection                                                           |
| `host_cleanup.interval`           | `1h`         | Stale-host cleanup cadence when `delay` is set                                                                                              |
| `host_cleanup.delay`              | —            | Remove hosts absent from the inventory snapshot and unseen for this duration                                                                |
| `tls.cert_file` / `tls.key_file`  | —            | Serve API and UI over HTTPS; both required, otherwise plain HTTP                                                                            |

River's client and migration logs are filtered independently of `log_level`,
so the default `warn` level suppresses its routine chatter. Strangle's own
`riverqueue`-tagged scheduler entries still follow `log_level`.

The store's GORM SQL statements are likewise filtered by their own
`database_logs.level`. At the default `warn` level only errors and slow
queries (over 200ms) are logged; `debug` logs every statement. The store's own
lifecycle entries (connection, migration) still follow `log_level`.

Retention and host cleanup are off until a limit is set; both accept
per-collection overrides in `collection.yml`. Only finished runs are pruned, so
an in-flight job cannot recreate a deleted record. The cleanup scope is the
collection, so same-named hosts elsewhere are unaffected. With TLS, both files
are read at startup and a partial configuration is rejected.

### Collection sandboxing

With `sandbox.enabled: true`, each collection gets dedicated workers: its
checkout is read-only, Ansible writes go to a private scratch directory, and
playbooks cannot read another collection's credentials. The policy is
best-effort Landlock — kernels without support log a warning and run without
isolation. The [validation collection](../tests/sandbox/validate/README.md)
checks it from inside a worker.

## UI authentication

Authentication is on as soon as at least one local account exists (accounts
live in the configured database), otherwise the server is open. Set
`auth_disable: true` to force it off even when accounts exist; the example
`config/server.yml` enables this for local use. Every authenticated `/api/v1`
request then needs a 12-hour session cookie or a user token, except health,
login, logout, `me`, the OpenAPI document and the Swagger UI. Manage accounts
with `strangle-cli user …` (see [CLI](cli.md)).

## API tokens

Bearer tokens are scoped to one org/collection pair; a token used on another
pair is rejected. A session or user token owns the tokens it manages; requests
without a user identity manage ownerless tokens, so no user account is required.
Create tokens in the UI under *Tokens* or with `strangle-cli token …` (see
[CLI](cli.md)). Only the SHA-256 digest is stored, and the raw `st_…` value is
printed once. Send it as `Authorization: Bearer st_…` or
`X-Strangle-Token: st_…`. The static `auth.token` is separate: it only opens the
collection `hook` route and is not a user account.

## collection.yml

The inventory of Ansible projects (targets) strangle applies:

```yaml
collections:
  - name: home                    # collection identifier
    org: lab                      # optional API group, defaults to "default"
    path: /path/to/ansible        # project directory, contains strangle.yml
    git:                          # optional upstream: strangle owns the checkout
      url: https://example.com/repo.git
      branch: main                # tracked branch, tag or commit (`ref` also accepted)
      token: "..."                # optional HTTPS credential
    retention:                    # optional overrides of server.yml limits
      max_age: 720h
      max_count: 1000
    host_cleanup:                 # optional override
      delay: 720h
```

Relative `path` values resolve against the directory of `collection.yml`. A
`git` block makes the target git-backed; see
[git-backed collections](git-collections.md).

## strangle.yml

One per target, at its root. Each `playbooks` entry is a named job:

```yaml
schedule: "*/5 * * * *"          # optional target default
options:                         # optional defaults for all jobs
  become: true
playbooks:
  - name: hypervisors
    playbook: hypervisor.yml
    inventory: inventory
    schedule: "0 3 * * 1"        # job schedule wins over target, then server
    options:
      user: kakwa
      become: false              # explicit override of the target default
```

`playbook` and `inventory` resolve against `working_dir` (default: the target
path); names must match `[A-Za-z0-9._-]`. Jobs wait for their first cron tick;
there is no startup run. Schedule precedence is **job → target → server**, with
five-field cron expressions and `@every`/`@hourly`/`@daily`/… descriptors.

In git-backed targets, `working_dir`, `playbook`, `inventory` and `schedule`
are Go templates with `{{ .Branch }}` (tracked ref) and `{{ .Name }}` (target
name), e.g. `inventory: inventories/{{ .Branch }}.ini`.

Run options: `user`, `become`, `become_method`, `become_user`,
`become_password_file`, `connection_password_file`, `vault_password_file` and
`ssh`. Password files avoid interactive prompts; `--diff` is always passed.
The Go-managed SSH transport is enabled with `options.ssh.enabled: true` and
configured as described in [SSH transport](ssh-transport.md).
