---
id: howto-server-setup
title: 'Set up key server parameters'
---

# Set up key server parameters

This guide sets up a working `server.yml` with the parameters every Strangle
deployment needs, then points it at your Ansible projects and starts the
server. For the exhaustive list of keys, see the
[server.yml reference](./020-reference-server-yml.md).

## 1. Write the server configuration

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
  dsn: postgres://strangle:change-me@127.0.0.1:5432/strangle

# Required: base64 AES key (16/24/32 bytes) protecting secret values and SSH
# private keys at rest. The server refuses to start without it.
encryption:
  key: <openssl rand -base64 32>
```

The parameters that matter most:

| Key              | Why it matters                                                                        |
| ---------------- | ------------------------------------------------------------------------------------- |
| `listen_addr`    | Where the API and UI listen; put a reverse proxy in front for TLS in production.      |
| `database.dsn`   | Everything stateful lives here; see [Set up the database](./011-howto-database.md).   |
| `encryption.key` | Generate with `openssl rand -base64 32`; losing it loses every stored secret.         |
| `workers`        | One worker per project by default; raise it for more concurrent runs per project.     |
| `schedule`       | Cron fallback (job → project → server precedence); cron uses the server's local time. |

## 2. Choose how users log in

Unless `auth_disable: true` (development only), at least one login backend
must be enabled, or the server refuses to start:

- **Local accounts** — enable `auth.local.enabled` and create the first
  account:

  ```sh
  ./bin/strangle-server user add admin --password-stdin -s server.yml
  ```

- **LDAP** — see [Set up LDAP authentication](./012-howto-ldap-auth.md).
- **OAuth2/OIDC** — see the
  [reference](./020-reference-server-yml.md#oauth2--oidc).

Map identities to Strangle roles with the `auth.roles` block; without it every
authenticated identity is an `admin`. See
[Roles](./020-reference-server-yml.md#roles).

## 3. Declare your projects

List the Ansible projects Strangle should manage in `project.yml`:

```yaml
projects:
  - name: site # globally unique
    path: /opt/strangle/site # contains strangle.yml
```

Each project directory needs a `strangle.yml` declaring its playbooks,
inventory and schedule:

```yaml
# /opt/strangle/site/strangle.yml
playbooks:
  - name: base
    playbook: ./site.yml
    inventory: ./inventory.yml
    schedule: '@every 30m'
    options:
      user: deploy
      become: true
```

`project.yml` and `strangle.yml` are fully documented in the
[projects reference](./021-reference-project-yml.md).

## 4. Start the server

```sh
./bin/strangle-server serve -s server.yml -p project.yml
```

Open `http://localhost:8080` (or your `listen_addr`) and sign in.

## Where to go next

- [Create the PostgreSQL database](./011-howto-database.md)
- [Set up LDAP authentication](./012-howto-ldap-auth.md)
- [Set up SSH](./013-howto-ssh.md) for real hosts
- [server.yml reference](./020-reference-server-yml.md) for TLS, retention,
  sandboxing and every other key
