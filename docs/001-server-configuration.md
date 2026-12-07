# 001. Server configuration

Configuration is YAML-only; unknown keys are rejected.

```sh
strangle-server serve [-s config/server.yml] [-c config/project.yml]
```

| Flag | File             | Default                |
| ---- | ---------------- | ---------------------- |
| `-s` | process settings | `./config/server.yml`  |
| `-c` | project list     | `./config/project.yml` |

Project files are described in [Projects and playbooks](003-projects.md).

## `server.yml`

| Key                              | Default                       | Meaning                                                                                         |
| -------------------------------- | ----------------------------- | ----------------------------------------------------------------------------------------------- |
| `listen_addr`                    | `:8080`                       | API and UI address.                                                                             |
| `log_level`                      | `info`                        | `debug`, `info`, `warn`, `error`; JSON logs on stderr.                                          |
| `river_logs.level`               | `warn`                        | River client/migrator logs.                                                                     |
| `database_logs.level`            | `warn`                        | GORM SQL logs; `debug` logs every query.                                                        |
| `schedule`                       | `@every 15m`                  | Fallback cron schedule.                                                                         |
| `database.dsn`                   | —                             | **Required.** `postgres://`/`postgresql://` selects PostgreSQL; anything else selects SQLite.   |
| `workers`                        | `1`                           | Worker processes per project.                                                                   |
| `workdir`                        | `workdir` beside `server.yml` | Worker sockets, sandbox scratch and runtime files. Relative paths resolve against `server.yml`. |
| `problem_docs_url`               | `https://github.com/kakwa/strangle/blob/main/docs/010-problems.md` | Base of the `type` URLs in the API's problem documents; must be an http(s) URL. See [API error types](010-problems.md). |
| `auth_disable`                   | `false`                       | Run the API open. Unless set, at least one login backend must be enabled or the server refuses to start. |
| `auth.token`                     | —                             | Static token accepted only on project `hook` routes.                                            |
| `auth.cli_token`                 | —                             | User API token for out-of-band API clients; ignored by the server.                              |
| `auth.local.enabled`             | `false`                       | Enable local user login (accounts from `strangle-server user add`).                             |
| `auth.roles.default`             | `viewer`                      | Role for identities without a more specific mapping.                                            |
| `auth.roles.users`               | —                             | `username: role` map; `viewer`, `machine`, `user`, `secret-manager` or `admin`.                 |
| `auth.roles.groups`              | —                             | `group: role` map applied to groups from the login backend.                                     |
| `auth.ldap.enabled`              | `false`                       | Enable LDAP login; `auth.ldap.url` and `base_dn` become required.                               |
| `auth.ldap.url`                  | —                             | LDAP/LDAPS URL (required when `auth.ldap.enabled`).                                             |
| `auth.ldap.base_dn`              | —                             | Base DN for user searches (required with `auth.ldap.url`).                                      |
| `auth.ldap.user_filter`          | `(uid=%s)`                    | Search filter; `%s` is replaced with the escaped username.                                      |
| `auth.ldap.bind_dn` / `bind_password` | —                         | Service account used before searching (directories without anonymous reads).                    |
| `auth.ldap.group_base_dn`        | —                             | Base DN for group searches; empty disables group (and group-role) resolution.                   |
| `auth.ldap.group_user_attr`      | `member`                      | Group attribute that lists member DNs.                                                          |
| `auth.ldap.skip_verify`          | `false`                       | Disable TLS certificate verification.                                                           |
| `auth.oauth2.enabled`            | `false`                       | Enable OAuth2/OIDC login; the client credentials and provider endpoints become required.        |
| `auth.oauth2.client_id` / `client_secret` | —                    | Registered OAuth2 client credentials (required when `auth.oauth2.enabled`).                    |
| `auth.oauth2.auth_url` / `token_url` / `user_info_url` | —          | Provider endpoints.                                                                             |
| `auth.oauth2.scopes`             | `openid profile email`        | Requested scopes.                                                                               |
| `auth.oauth2.redirect_url`       | —                             | Must point at this server's `/api/v1/login/oauth2/callback`.                                    |
| `auth.oauth2.username_claim`     | `preferred_username`          | Userinfo claim carrying the username (falls back to `sub`).                                     |
| `auth.oauth2.groups_claim`       | —                             | Userinfo claim carrying group names (list or comma string); empty disables group-role mapping.  |
| `auth.oauth2.skip_verify`        | `false`                       | Disable TLS certificate verification.                                                           |
| `encryption.key`                 | —                             | **Required.** Base64 AES key (16/24/32 bytes); secret values and SSH private keys are always encrypted at rest in the database. The server refuses to start without it. See [Encryption at rest](009-encryption-at-rest.md). |
| `sandbox.enabled`                | `false`                       | Enable Landlock worker isolation.                                                               |
| `sandbox.read_only`              | —                             | Extra readable paths.                                                                           |
| `sandbox.writable`               | —                             | Extra writable paths.                                                                           |
| `sandbox.exec_allow`             | —                             | Extra executable binaries.                                                                      |
| `sandbox.etc_allow`              | —                             | Extra readable `/etc` entries.                                                                  |
| `retention.interval`             | `1h` when enabled             | Prune cadence.                                                                                  |
| `retention.max_age`              | —                             | Delete finished runs older than this.                                                           |
| `retention.max_count`            | —                             | Keep the newest N finished runs per project.                                                    |
| `rotation.interval`              | —                             | Automatic rotation cadence; zero disables it.                                                   |
| `rotation.silence`               | —                             | Raise `secret.silent` after this quiet period.                                                  |
| `host_cleanup.interval`          | `1h` when enabled             | Stale-host cleanup cadence.                                                                     |
| `host_cleanup.delay`             | —                             | Remove hosts unseen for this long.                                                              |
| `vault`                          | —                             | Vault/OpenBao block for vault-type secrets.                                                     |
| `tls.enabled`                    | `false`                       | Serve the API and UI over HTTPS; both files below are then required.                            |
| `tls.cert_file` / `tls.key_file` | —                             | The TLS certificate and key; only used when `tls.enabled` is set.                               |

Minimal example:

```yaml
listen_addr: ":8080"
log_level: info
schedule: "@every 15m"
workers: 2
database:
  dsn: postgres://postgres@127.0.0.1:5432/strangle
encryption:
  key: <openssl rand -base64 32>
```

## Database

`database.dsn` is required because runs, users, tokens, secrets and the job queue share it. PostgreSQL is recommended for production; River's SQLite driver is experimental.

## Retention and host cleanup

Retention and host cleanup are off until a limit is set. Only finished runs are pruned. A host is removed only after it disappears from the inventory snapshot and has not been seen for `host_cleanup.delay`. Projects can override retention limits and cleanup delay, not the interval.

## Project sandboxing

`sandbox.enabled: true` applies a Landlock policy per worker:

- Reads: project checkout, `/usr`, a small `/etc` set, configured SSH/CA paths and `sandbox.read_only`.
- Writes: private scratch and runtime directories plus `sandbox.writable`; the checkout stays read-only.
- Exec: shell, `mkdir`, `rm`, `chmod`, `sudo`, local `python3`, plus `sandbox.exec_allow`.

Kernels without Landlock log a warning and run without isolation. Denied execution or writes fail the task.
