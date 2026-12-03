# Configuration

Configuration is file-only: three YAML kinds, no environment variables.

```sh
strangle-server serve [-s config/server.yml] [-c config/project.yml]
```

| Flag   | File             | Default                   |
| ------ | ---------------- | ------------------------- |
| `-s`   | process settings | `./config/server.yml`     |
| `-c`   | project list      | `./config/project.yml` |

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
| `sandbox.enabled`                 | `false`      | Landlock isolation, one worker set per project                                                                                           |
| `sandbox.read_only`               | —            | Extra absolute paths every sandboxed worker may read                                                                                     |
| `sandbox.writable`                | —            | Extra absolute paths a sandboxed worker may write; project directories stay read-only                                                     |
| `sandbox.exec_allow`              | —            | Extra binaries a sandboxed worker may execute on localhost (defaults: sh wrapper, mkdir, rm, chmod, sudo, python3)                          |
| `sandbox.etc_allow`               | —            | Extra `/etc` entries a sandboxed worker may read, beyond the default set                                                                  |
| `retention.interval`              | `1h`         | Prune cadence when `max_age`/`max_count` is set                                                                                             |
| `retention.max_age` / `max_count` | —            | Delete finished runs older than the duration / beyond the newest N per project                                                           |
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
per-project overrides in `project.yml`. Only finished runs are pruned, so
an in-flight job cannot recreate a deleted record. The cleanup scope is the
project, so same-named hosts elsewhere are unaffected. With TLS, both files
are read at startup and a partial configuration is rejected.

### Project sandboxing

With `sandbox.enabled: true`, each project gets dedicated workers: its
checkout is read-only, Ansible writes go to a private scratch directory, and
playbooks cannot read another project's credentials. The policy is
best-effort Landlock — kernels without support log a warning and run without
isolation. The [validation project](../tests/sandbox/validate/README.md)
checks it from inside a worker.

The per-worker policy, in full:

- **Reads** are limited to the project's checkout and working directory,
  `/usr`, the strangle binary's directory, a small `/etc` set (`passwd`,
  `group`, `hosts`, `resolv.conf`, `nsswitch.conf`, `services`, `protocols`,
  `localtime`, `sudoers`, `sudoers.d` and `ssl`), the SSH/certificate paths
  the project configures, and `sandbox.read_only`. Everything else under
  `/etc` is denied; extend it with `sandbox.etc_allow`.
- **Writes** go only to the worker's private scratch directory (Ansible temp
  files, HOME and cache are redirected into it) and its per-project runtime
  directory, plus `sandbox.writable`. The project checkout is never writable.
- **Execution** is denied everywhere except an allow list: the `/bin/sh`
  wrapper, `mkdir`, `rm`, `chmod`, `sudo` and the local `python3`
  interpreters (the versioned ones included, because interpreter discovery
  may pick a different one than `/usr/bin/python3` points at). Commands that
  a playbook runs on `localhost` need an entry in `sandbox.exec_allow` — and
  so do the interpreters of scripts they invoke through a shebang (e.g.
  `pvesh` runs under `/usr/bin/perl`). A `become: true` task on localhost
  inherits the sandbox, so the privilege escalation itself is confined too.

A denied execution surfaces as a task failure (the command exits with
"permission denied"); a denied write fails the task that performs it.

## UI authentication

Authentication is on as soon as at least one local account exists (accounts
live in the configured database), otherwise the server is open. Set
`auth_disable: true` to force it off even when accounts exist; the example
`config/server.yml` enables this for local use. Every authenticated `/api/v1`
request then needs a 12-hour session cookie or a user token, except health,
login, logout, `me`, the OpenAPI document and the Swagger UI. Manage accounts
with `strangle-cli user …` (see [CLI](cli.md)).

## API tokens

Bearer tokens are scoped to one project; a token used on another project is
rejected. A session or user token owns the tokens it manages; requests
without a user identity manage ownerless tokens, so no user account is
required.
Create tokens in the UI under *Tokens* or with `strangle-cli token …` (see
[CLI](cli.md)). Only the SHA-256 digest is stored, and the raw `st_…` value is
printed once. Send it as `Authorization: Bearer st_…` or
`X-Strangle-Token: st_…`. The static `auth.token` is separate: it only opens the
project `hook` route and is not a user account.

## project.yml

The inventory of Ansible projects strangle applies:

```yaml
projects:
  - name: home                    # project identifier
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

Relative `path` values resolve against the directory of `project.yml`. A
`git` block makes the project git-backed; see
[git-backed projects](git-projects.md).

## strangle.yml

One per project, at its root. Each `playbooks` entry is a named job:

```yaml
schedule: "*/5 * * * *"          # optional project default
options:                         # optional defaults for all jobs
  become: true
playbooks:
  - name: hypervisors
    playbook: hypervisor.yml
    inventory: inventory
    schedule: "0 3 * * 1"        # job schedule wins over project, then server
    secrets: [db_creds]          # optional: names resolved at run time
    options:
      user: kakwa
      become: false              # explicit override of the project default
```

`playbook` and `inventory` resolve against `working_dir` (default: the project
path); names must match `[A-Za-z0-9._-]`. Jobs wait for their first cron tick;
there is no startup run. Schedule precedence is **job → project → server**, with
five-field cron expressions and `@every`/`@hourly`/`@daily`/… descriptors.

In git-backed projects, `working_dir`, `playbook`, `inventory` and `schedule`
are Go templates with `{{ .Branch }}` (tracked ref) and `{{ .Name }}` (project
name), e.g. `inventory: inventories/{{ .Branch }}.ini`.

Run options: `user`, `become`, `become_method`, `become_user`,
`become_password_file`, `connection_password_file`, `vault_password_file` and
`ssh`. Password files avoid interactive prompts; `--diff` is always passed.
The Go-managed SSH transport is enabled with `options.ssh.enabled: true` and
configured as described in [SSH transport](ssh-transport.md).

## Secrets

A playbook may declare the secrets it needs with a `secrets:` list of names.
The names follow the same rules as a playbook name (`[A-Za-z0-9._-]`). At run
time each name is resolved against the project's stored secrets and exposed to
Ansible under one namespaced dictionary:

```yaml
playbooks:
  - name: hypervisors
    playbook: hypervisor.yml
    secrets: [db_creds, api_token]
```

Inside the playbook the values are available as `{{ strangle_secrets.db_creds }}`
and `{{ strangle_secrets.api_token }}`.

A value is stored as a string. If it parses as a JSON object or array it is
passed to Ansible as that structured value; otherwise it is passed as the raw
string, which a playbook can decode itself with `lookup('pipe', 'jq')` or
`from_json`. A playbook that declares a secret the project has not stored
fails the run before any task starts, rather than running with a hole in it.

Secrets are managed per project through the API
(`GET/POST /api/v1/projects/{project}/secrets`,
`PUT/DELETE …/secrets/{name}`, and `GET …/secrets/export`) and the *Secrets*
screen in the UI. A value is shown exactly once, on creation and on rotation;
list and detail responses never return it. Only the export endpoint returns
values, and only for the whole project at once.

Secrets are stored in the project's database. They are **not** encrypted
at rest — treat the database with the same care as the private SSH keys it
already holds, or encrypt the volume. Values are also scrubbed from run output:
every secret value (and, for structured values, every string inside them) is
replaced with `******` in diffs, task errors, and the captured output before
any of it is stored. Rotated secrets stay covered: each rotation pushes the
previous value onto an internal `__old_values__<name>` history (last 10
values), and the worker masks those old values as well, so both sides of a
diff of a changed secret come out masked.
