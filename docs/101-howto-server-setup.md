---
id: howto-server-setup
title: 'Set up Strangle Server'
---

# Set up Strangle Server

This section covers the base setup of a Strangle server:

- creation of the PostgreSQL database
- configuration of `server.yml`
- simple `project.yml` & `strangle.yml`
- creation of a local admin user

## 1. Create the database and its account

Strangle requires a database to run.

For a production setup, PostgreSQL is the recommended option:

Install and connect to the database:

```shell
# Install PostgreSQL (Debian/Ubuntu)
sudo apt install postgresql

# Connect to postgres
sudo -u postgres '/usr/bin/psql'
```

Create DB:

```sql
CREATE ROLE strangle LOGIN PASSWORD '<change-me>';
CREATE DATABASE strangle OWNER strangle;
```

> [!TIP]
> For local tests and demos, SQLite is available, but should be considered **experimental and unstable**.
>
> ```yaml
> database:
>   dsn: sqlite://strangle.db
> ```

## 2. Tune the server configuration

Create `server.yml` with the main settings:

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
  # TLS DSN: postgres://strangle:<change-me>@db.example.com:5432/strangle?sslmode=verify-full
  # Skip certificate verification: use "?sslmode=require" in the DSN instead of "sslmode=verify-full"
  # Custom CA: add "&sslrootcert=/etc/strangle/pg-ca.pem" to the DSN

# Required: base64 AES key (16/24/32 bytes) protecting secrets and SSH private keys at rest.
# Generate it with:
#   openssl rand -base64 32
encryption:
  key: <base64-key>

# Local auth backend for API & UI; LDAP and OAuth2 are also available
auth:
  local:
    enabled: true
```

Optional: serve the API and UI over HTTPS. Both files become required when
`tls.enabled` is set:

```yaml
tls:
  enabled: true
  cert_file: /etc/strangle/tls.crt
  key_file: /etc/strangle/tls.key
```

Optional: tune the logs of the River job queue and the GORM SQL queries
independently of `log_level`. Both default to `warn`; `debug` logs every
query:

```yaml
river_logs:
  level: warn
database_logs:
  level: warn
```

Optional: prune the run history. The block is off until it is set; unset
limits default to 180 days and 10000 runs, and a negative value (`-1h` /
`-1`) means never clean:

```yaml
retention:
  interval: 1h # pruning job cadence
  max_age: 720h # delete finished runs older than this
  max_count: 1000 # keep the newest N finished runs per project
```

## 3. Point to an Ansible project

Strangle requires a `project.yml` file to know the location of your playbooks:

```yaml
projects:
  - name: site
    path: ./mysite/
```

> [!TIP]
> For more complex configuration (git in particular), check [Set up an Ansible project](./102-howto-project-setup.md).

Inside the project itself, you also need a `strangle.yml` file telling Strangle how to run the playbook(s):

```yaml
playbooks:
  - name: hypervisors
    playbook: site.yml
    inventory: inventory/hypervisors.yml
```

## 4. Create an admin user

With local auth enabled, you need to create at least one account in the Strangle DB:

```sh
./bin/strangle-server user add admin --role admin -s server.yml
```

> [!TIP]
> The `STRANGLE_USER_ADD_PASSWORD` environment variable can be used to script user creation and avoid the password prompt.

> [!TIP]
> [LDAP](./105-howto-ldap-auth.md) and [OIDC](./104-howto-oidc-auth.md) authentication are also available. See the [Authentication overview](./103-howto-auth.md) for login backends and role resolution.

## 5. Start the server

```sh
./bin/strangle-server serve -s server.yml -p project.yml
```

The DB schema is created/migrated automatically at startup.

Once initialized, the server should become available at `http://localhost:8080`.

## Links & Next steps

- [Set up an Ansible project](./102-howto-project-setup.md) - Register a project and declare its playbooks
- [Authentication overview](./103-howto-auth.md) - Login backends, roles and group-to-role mapping
- [Set up local authentication](./103-howto-local-auth.md) - Create and manage local login accounts
- [Set up OIDC authentication](./104-howto-oidc-auth.md) - OAuth2/OIDC login with group-to-role mapping
- [Set up LDAP authentication](./105-howto-ldap-auth.md) - LDAP login with group-to-role mapping
- [server.yml reference](./202-reference-server-yml.md) - Full configuration file parameters reference
