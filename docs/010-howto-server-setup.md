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

```shell
# install pg (Debian/Ubuntu)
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
  # TLS dsn: postgres://strangle:<change-me>@db.example.com:5432/strangle?sslmode=verify-full&sslrootcert=/etc/strangle/pg-ca.pem
  # Skip certificate verification: "?sslmode=require" to the DSN instead of "sslmode=verify-full"

# Required: base64 AES key (16/24/32 bytes) protecting secrets and SSH private keys at rest.
# Generate it with:
#   openssl rand -base64 32
encryption:
  key: <base64-key>

# Local auth backend for API & UI, ldap and oauth also available
auth:
  local:
    enabled: true
```

## 3. Point project at it

Strangle requires a `project.yml` file to know the location of your playbooks:

```yaml
projects:
  - name: site
    path: ./mysite/
```

Inside the project directory, you need to add a `strangle.yml` telling Strangle how to run the playbook(s):

```yaml
playbooks:
  - name: hypervisors
    playbook: site.yml
    inventory: inventory/hypervisors.yml
```

## 4. Create admin user

Create a local account with the `admin` role. The password is prompted for on
the terminal, or read from stdin with `--password-stdin` / the
`STRANGLE_USER_ADD_PASSWORD` environment variable:

```sh
./bin/strangle-server user add admin --role admin -s server.yml
```

This stores the account and its roles in the configured database. Local login
must be enabled in `server.yml` (`auth.local.enabled: true`).

## 5. Start the server

```sh
./bin/strangle-server serve -s server.yml -p project.yml
```

The DB schema is created/migrated automatically at startup.

Once initialized, the server should become available at `http://localhost:8080`.

## Links & Next steps

- [Set up an Ansible project](./011-howto-project-setup.md) - Register a project and declare its playbooks
- [Set up local authentication](./014-howto-local-auth.md) - Create and manage local login accounts
- [Set up OIDC authentication](./012-howto-oidc-auth.md) - OAuth2/OIDC login with group-to-role mapping
- [Set up LDAP authentication](./013-howto-ldap-auth.md) - LDAP login with group-to-role mapping
- [server.yml reference](./022-reference-server-yml.md) - Full configuration file parameters reference
