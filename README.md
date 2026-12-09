# Strangle

[![CI](https://github.com/kakwa/strangle/actions/workflows/ci.yml/badge.svg)](https://github.com/kakwa/strangle/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/kakwa/strangle/branch/main/graph/badge.svg)](https://codecov.io/gh/kakwa/strangle)
<img src="ui/public/assets/strangle_logo.svg" alt="Strangle logo" width="160" align="right" />

Strangle is an Ansible control server that keeps your infrastructure in sync with your playbooks.

It provides a sandboxed environment to execute playbooks on a regular schedule, reporting errors and resource changes.

It also comes with other features like `Ansible Facts` recording, `Secret Management`, `Git/Webhook` integration, `Vault/OpenBao` integration or on-demand triggers.

Full documentation: [docs/](docs/README.md).

## Build from source

### Build dependencies

```sh
sudo apt install \
  ansible build-essential golang-go nodejs npm pkg-config python3 python3-dev
```

(`ansible` and `python3` are also runtime dependencies).

### Build

Compiling `./bin/strangle-server`:

```sh
make build
```

## Run strangle

1. **Configure the server and projects.** Copy/edit the configuration files:

```sh
vim config/server.yml    # listen address, database DSN, auth, encryption key, ...
vim config/project.yml   # list the Ansible projects strangle manages
```

See [docs/001-server-configuration.md](docs/001-server-configuration.md) and [docs/002-projects.md](docs/002-projects.md).

2. **Add a `strangle.yml` to each Ansible project.** Each project directory referenced by `project.yml` must contain a `strangle.yml` declaring its playbooks (inventory, options, schedule). For example:

```yaml
# strangle.yml (at the root of your Ansible project)
playbooks:
  - name: base
    playbook: ./site.yml
    inventory: ./inventory.yml
    schedule: '@every 30m'
    options:
      user: deploy
      become: true
```

See [docs/002-projects.md](docs/002-projects.md).

3. **Create a local user (if using local auth).** When `auth.local.enabled` is set (and `auth_disable` is not), create an account:

```sh
./bin/strangle-server user add admin --password-stdin -s config/server.yml
```

4. **Start the server:**

```sh
./bin/strangle-server serve -s config/server.yml -p config/project.yml
```

Open <http://localhost:8080>.

## Running Strangle with Demo/Dev Podman Sandbox Stack

You can also test Strangle in the dev, self-contained local stack (Vault, PostgreSQL, LDAP, Keycloak and four simulated SSH nodes) for a more prod-like setup.

### 1. Install dependencies

Build dependencies (plus Podman):

```sh
sudo apt install \
  ansible build-essential golang-go nodejs npm pkg-config podman python3 python3-dev
```

### 2. Start the dependencies

```sh
make start-deps
```

`make start-deps` also prints the Vault AppRole `role_id`/`secret_id`. Use `make stop-deps` to tear the stack down.

### 3. Build, load test data, and run

```sh
# Build
make build

# Load the test dataset into the local test DB (projects, shared SSH key, demo secret)
go run ./tests/stackload

# Run against the Podman test stack configuration (auth disabled)
./bin/strangle-server serve -s tests/server.yml -p tests/project.yml

# Or with Keycloak (OAuth2/OIDC) login pre-enabled
# (Keycloak admin console: <http://127.0.0.1:10443>, `admin` / `admin`.)
./bin/strangle-server serve -s tests/server-oauth.yml -p tests/project.yml
```

Then sign in at <http://localhost:8080>. With the OAuth2 config, use one of the
pre-provisioned Keycloak users (password = username), named after their Strangle
role. Roles are mapped from a Keycloak claim (`roles`) via
`auth.roles.groups` in `tests/server-oauth.yml` (claim-based, not per-user):

| Username         | Password         | Strangle role    |
| ---------------- | ---------------- | ---------------- |
| `admin`          | `admin`          | `admin`          |
| `secret-manager` | `secret-manager` | `secret-manager` |
| `user`           | `user`           | `user`           |
| `machine`        | `machine`        | `machine`        |
| `viewer`         | `viewer`         | `viewer`         |

### Test stack credentials (quick reference)

| Service                               | Login                                        | Notes                                                                                      |
| ------------------------------------- | -------------------------------------------- | ------------------------------------------------------------------------------------------ |
| Strangle UI                           | _(none, auth disabled)_                      | with `tests/server.yml`; use `tests/server-oauth.yml` for Keycloak login                   |
| Vault (dev)                           | token `root`                                 | AppRole credentials printed by `make start-deps`                                           |
| PostgreSQL                            | `postgres` / _(no password, trust auth)_     | `postgres://postgres@127.0.0.1:5432/strangle`                                              |
| LDAP                                  | admin `cn=admin,dc=example,dc=com` / `admin` | service user `uid=strangle,ou=people,dc=example,dc=com` / `strangle`                       |
| Keycloak (admin)                      | `admin` / `admin`                            | <http://127.0.0.1:10443> (console)                                                         |
| Keycloak (test users)                 | see table above (password = username)        | OIDC users mapped to Strangle roles (`oauth` realm, client `strangle` / `strangle-secret`) |
| SSH nodes (node-1..node-4, 2201-2204) | `abc` / `node-1-password`..`node-4-password` | shared key in `docker-compose/ssh/` (loaded by `tests/stackload`)                          |

For details, see [tests/README.md](tests/README.md) and [docker-compose/README.md](docker-compose/README.md).

## Documentation

- User & operator docs: [docs/](docs/README.md)
- Architecture docs: [docs/developpement/001-architecture.md](docs/developpement/001-architecture.md) (see also [code layout](docs/developpement/002-code-layout.md) and [DB schema](docs/developpement/003-database-schema.md))
