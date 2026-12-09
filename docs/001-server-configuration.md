# 001. Server configuration

Configuration is YAML-only. Unknown keys are rejected in `strangle.yml` but silently ignored in `server.yml` and `project.yml`, so a typo there is accepted without an error.

```sh
strangle-server serve [-s config/server.yml] [-p config/project.yml]
```

| Flag | File            | Note     |
| ---- | --------------- | -------- |
| `-s` | server settings | required |
| `-p` | project list    | required |

Project files are described in [Projects and playbooks](002-projects.md).

## `server.yml`

### Server settings

| Key                              | Default                                                            | Description                                                                                                                                                                  |
| -------------------------------- | ------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `listen_addr`                    | `:8080`                                                            | API and UI address.                                                                                                                                                          |
| `tls.enabled`                    | `false`                                                            | Serve the API and UI over HTTPS; both files below are then required.                                                                                                         |
| `tls.cert_file` / `tls.key_file` | —                                                                  | The TLS certificate and key; only used when `tls.enabled` is set.                                                                                                            |
| `log_level`                      | `info`                                                             | `debug`, `info`, `warn`, `error` (`warning` is accepted as an alias for `warn`); JSON logs on stderr.                                                                        |
| `river_logs.level`               | `warn`                                                             | River client/migrator logs.                                                                                                                                                  |
| `database_logs.level`            | `warn`                                                             | GORM SQL logs; `debug` logs every query.                                                                                                                                     |
| `schedule`                       | `@every 15m`                                                       | Fallback cron schedule.                                                                                                                                                      |
| `workers`                        | `1`                                                                | Worker processes spawned per project. Each owns one embedded Ansible interpreter, so more workers allow more concurrent runs.                                                |
| `workdir`                        | `workdir` beside `server.yml`                                      | Worker sockets, sandbox manifests, per-project scratch directories and each worker's embedded Ansible plugins. Relative paths resolve against the directory of `server.yml`. |
| `problem_docs_url`               | `https://github.com/kakwa/strangle/blob/main/docs/999-problems.md` | Base URL in the API's problem documentation ([API error types](999-problems.md)).                                                                                            |

### Database

| Key            | Default | Description                                                                                                                                                                                                                                                                           |
| -------------- | ------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `database.dsn` | —       | Database connection string. `postgres://` (or `postgresql://`) selects PostgreSQL; anything else selects SQLite. Examples: `postgres://user:pwd@db.example:5432/strangle`, `sqlite://strangle-test.db`. The job queue is PostgreSQL-only, so a full server needs a `postgres://` DSN. |

### Encryption

| Key              | Default | Description                                                                                                                                                                                                                  |
| ---------------- | ------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `encryption.key` | —       | **Required.** Base64 AES key (16/24/32 bytes); secret values and SSH private keys are always encrypted at rest in the database. The server refuses to start without it. See [Encryption at rest](007-encryption-at-rest.md). |

### Authentication

At least one login backend must be enabled unless `auth_disable` is set. The backends are **local** accounts, **LDAP** and **OAuth2/OIDC**; group roles are resolved from whichever backend the identity came from.

| Key                  | Default  | Description                                                                                                     |
| -------------------- | -------- | --------------------------------------------------------------------------------------------------------------- |
| `auth_disable`       | `false`  | Run the API open (development only); unless set, at least one login backend must be enabled.                    |
| `auth.local.enabled` | `false`  | Enable local strangle user login (accounts created via `strangle-server user add`).                             |
| `auth.roles.default` | `viewer` | Role every identity gets unless a user or group mapping grants a higher one; `none` denies unmapped identities. |
| `auth.roles.users`   | —        | User-to-role mapping, applied on top of the default.                                                            |
| `auth.roles.groups`  | —        | `group: role` map applied to groups from the login backend.                                                     |

#### LDAP

| Key                         | Default    | Description                                                                            |
| --------------------------- | ---------- | -------------------------------------------------------------------------------------- |
| `auth.ldap.enabled`         | `false`    | Enable LDAP login; `url` and `base_dn` become required.                                |
| `auth.ldap.url`             | —          | LDAP/LDAPS URL (required when enabled).                                                |
| `auth.ldap.base_dn`         | —          | Base DN for user searches (required with `url`).                                       |
| `auth.ldap.user_filter`     | `(uid=%s)` | Search filter for user entries; `%s` is replaced with the escaped username.            |
| `auth.ldap.bind_dn`         | —          | Service account used before searching (directories without anonymous reads).           |
| `auth.ldap.bind_password`   | —          | Service account password.                                                              |
| `auth.ldap.group_base_dn`   | —          | Base DN for group searches; empty disables group (and group-role) resolution.          |
| `auth.ldap.group_user_attr` | `member`   | Group attribute that lists member DNs.                                                 |
| `auth.ldap.ca_file`         | —          | PEM file of CA certificates trusted for an `ldaps://` URL; system root CAs when empty. |
| `auth.ldap.skip_tls_verify` | `false`    | Disable TLS certificate verification.                                                  |

#### OAuth2 / OIDC

| Key                           | Default                | Description                                                                                        |
| ----------------------------- | ---------------------- | -------------------------------------------------------------------------------------------------- |
| `auth.oauth2.enabled`         | `false`                | Enable OAuth2/OIDC login; client credentials and provider endpoints become required.               |
| `auth.oauth2.client_id`       | —                      | Registered OAuth2 client credentials (required when enabled).                                      |
| `auth.oauth2.client_secret`   | —                      | Registered OAuth2 client credentials (required when enabled).                                      |
| `auth.oauth2.auth_url`        | —                      | Provider authorization endpoint.                                                                   |
| `auth.oauth2.token_url`       | —                      | Provider token endpoint.                                                                           |
| `auth.oauth2.user_info_url`   | —                      | Provider userinfo endpoint.                                                                        |
| `auth.oauth2.scopes`          | `openid profile email` | Requested scopes.                                                                                  |
| `auth.oauth2.redirect_url`    | —                      | Must point at this server's `/api/v1/login/oauth2/callback`.                                       |
| `auth.oauth2.username_claim`  | `preferred_username`   | Userinfo claim carrying the username (falls back to `sub`).                                        |
| `auth.oauth2.groups_claim`    | —                      | Userinfo claim carrying group names (list or comma string); empty disables group-role mapping.     |
| `auth.oauth2.ca_file`         | —                      | PEM file of CA certificates trusted for the provider's TLS connection; system root CAs when empty. |
| `auth.oauth2.skip_tls_verify` | `false`                | Disable TLS certificate verification.                                                              |

### Roles

Available roles, in increasing order of privilege:

| Role             | Grants                                                                                                                                                                       |
| ---------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `none`           | No access. Only valid as `auth.roles.default`, to deny identities that match no explicit mapping.                                                                            |
| `viewer`         | Read projects, runs and hosts.                                                                                                                                               |
| `machine`        | A machine-to-machine identity: viewer reads plus the [secret version ticker](004-secrets.md#rotation) and the project sync hook; it cannot trigger runs or manage resources. |
| `user`           | Trigger runs, accept host keys and manage run artifacts, on top of `viewer`.                                                                                                 |
| `secret-manager` | Manage secrets and SSH keys, on top of `user`. API tokens, projects and users stay `admin` territory.                                                                        |
| `admin`          | Manage projects, users and tokens, on top of `secret-manager`.                                                                                                               |

Resolution takes the **highest** of the default role, the role mapped for the username and the roles mapped for each of the identity's groups; a lower mapping never downgrades. Local accounts have no groups, so for them only the default and user mappings apply. When the `auth.roles` block is absent entirely, every authenticated identity is an `admin` — set it to restrict access.

### Sandboxing

Landlock worker isolation is **enabled by default**: each worker is pinned to its own project and can only read its checkout, a limited set of system paths and the paths listed below. Execution is denied except for an allow list, and writes go to a private scratch directory. Set `sandbox.enabled: false` to run without isolation.

| Key                   | Default | Description                                                                |
| --------------------- | ------- | -------------------------------------------------------------------------- |
| `sandbox.enabled`     | `true`  | Enable Landlock worker isolation.                                          |
| `sandbox.read_allow`  | —       | Extra readable paths, including any `/etc` entries beyond the default set. |
| `sandbox.write_allow` | —       | Extra writable paths.                                                      |
| `sandbox.exec_allow`  | —       | Extra executable binaries.                                                 |

By default a Landlock policy is applied per worker:

- Reads: project checkout, `/usr`, `/proc`, a default `/etc` set (`passwd`, `group`, `hosts`, `resolv.conf`, `nsswitch.conf`, `services`, `protocols`, `localtime`, `ld.so.cache`, `ssl`), configured SSH/CA paths and `sandbox.read_allow`.
- Writes: private scratch and runtime directories plus `sandbox.write_allow`; the checkout stays read-only.
- Exec: `/bin/sh`, `env`, the linker tools (`ldconfig`, `ld`), network setup tools (`ip`, `ifconfig`, `route`), local `python3` interpreters, plus `sandbox.exec_allow`.

Kernels without Landlock log a warning and run without isolation. Denied execution or writes fail the task.

### Retention and host cleanup

| Key                     | Default           | Description                                  |
| ----------------------- | ----------------- | -------------------------------------------- |
| `retention.interval`    | `1h` when enabled | Prune cadence.                               |
| `retention.max_age`     | —                 | Delete finished runs older than this.        |
| `retention.max_count`   | —                 | Keep the newest N finished runs per project. |
| `host_cleanup.interval` | `1h` when enabled | Stale-host cleanup cadence.                  |
| `host_cleanup.delay`    | —                 | Remove hosts unseen for this long.           |

Retention and host cleanup are off until a limit is set. Only finished runs are pruned. A host is removed only after it disappears from the inventory snapshot and has not been seen for `host_cleanup.delay`. Projects can override retention limits and cleanup delay, not the interval.

### Vault

| Key     | Default | Description                                                                                          |
| ------- | ------- | ---------------------------------------------------------------------------------------------------- |
| `vault` | —       | Optional Vault/OpenBao block for vault-type secrets; active when `addr` is set. Strangle only reads. |

See [Vault secrets](005-secrets-vault.md) for the block's fields.

### Minimal example

```yaml
listen_addr: ':8080'
log_level: info
schedule: '@every 15m'
workers: 2
database:
  dsn: postgres://postgres@127.0.0.1:5432/strangle
encryption:
  key: <openssl rand -base64 32>
```

### Sample configuration

A fully commented `server.yml` with every key set. Values in angle brackets are placeholders.

```yaml
# Server settings.
listen_addr: ':8080' # API and UI address
tls: # serve the API and UI over HTTPS; both files are then required
  enabled: true
  cert_file: /etc/strangle/tls.crt
  key_file: /etc/strangle/tls.key
log_level: info # debug, info, warn, error; JSON logs on stderr
river_logs:
  level: warn # River client/migrator logs
database_logs:
  level: warn # GORM SQL logs; debug logs every query
schedule: '@every 15m' # fallback cron schedule
workers: 2 # worker processes per project
workdir: workdir # worker sockets, scratch and runtime files; relative paths resolve against this file
problem_docs_url: https://github.com/kakwa/strangle/blob/main/docs/999-problems.md # base of the problem-document type URLs

# Runs, users, tokens, secrets and the job queue share this database.
# postgres:// or postgresql:// selects PostgreSQL; anything else selects SQLite.
database:
  dsn: postgres://strangle:change-me@127.0.0.1:5432/strangle

# Base64 AES key (16/24/32 bytes). Required: secret values and SSH private
# keys are always encrypted at rest. Generate with `openssl rand -base64 32`.
encryption:
  key: <openssl rand -base64 32>

# Run the API open (development only). Unless set, at least one login
# backend below must be enabled or the server refuses to start.
auth_disable: false

auth:
  local:
    enabled: true # local user login (accounts from `strangle-server user add`)
  roles:
    default: viewer # role for identities without a more specific mapping
    users:
      alice: admin
      bob: user
    groups:
      ops: secret-manager # applied to groups from the login backend
  ldap:
    enabled: true
    url: ldaps://ldap.example.com
    base_dn: ou=people,dc=example,dc=com
    user_filter: (uid=%s) # %s is replaced with the escaped username
    bind_dn: cn=service,dc=example,dc=com # service account for directories without anonymous reads
    bind_password: <password>
    group_base_dn: ou=groups,dc=example,dc=com # empty disables group (and group-role) resolution
    group_user_attr: member
    # ca_file: /etc/ssl/certs/ldap-ca.pem  # CA for an ldaps:// url; system roots otherwise
    skip_tls_verify: false
  oauth2:
    enabled: true
    client_id: strangle
    client_secret: <client-secret>
    auth_url: https://idp.example.com/realms/strangle/protocol/openid-connect/auth
    token_url: https://idp.example.com/realms/strangle/protocol/openid-connect/token
    user_info_url: https://idp.example.com/realms/strangle/protocol/openid-connect/userinfo
    scopes: [openid, profile, email]
    redirect_url: https://strangle.example.com/api/v1/login/oauth2/callback
    username_claim: preferred_username
    groups_claim: groups # empty disables group-role mapping
    # ca_file: /etc/ssl/certs/idp-ca.pem  # CA for the provider's TLS connection; system roots otherwise
    skip_tls_verify: false

# Landlock worker isolation; enabled by default.
sandbox:
  enabled: true
  read_allow:
    - /opt/roles # extra readable paths (also for /etc entries, e.g. /etc/machine-id)
  write_allow:
    - /var/cache/strangle # extra writable paths; the checkout stays read-only
  exec_allow:
    - /usr/bin/pvesh # extra executable binaries

# Retention: prune finished runs. Disabled until max_age or max_count is set;
# both limits may be combined.
retention:
  interval: 1h
  max_age: 720h # delete finished runs older than this
  max_count: 1000 # keep the newest N finished runs per project

# Stale-host cleanup: remove hosts unseen for the delay once they disappear
# from the inventory snapshot. Disabled until delay is set.
host_cleanup:
  interval: 1h
  delay: 720h

# Vault/OpenBao KV v2 backend for vault-type secrets; strangle only reads.
# The AppRole needs read access to the used KV paths.
vault:
  addr: https://vault.example.com
  namespace: '' # Enterprise namespaces; empty for single-tenant
  kv: secret # KV v2 mount
  auth_mount: approle
  role_id_file: /run/secrets/vault_role_id # or role_id: <inline>
  secret_id_file: /run/secrets/vault_secret_id # or secret_id: <inline>
  ca_cert_file: /etc/ssl/vault-ca.pem
```
