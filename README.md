# Strangle

[![CI](https://github.com/kakwa/strangle/actions/workflows/ci.yml/badge.svg)](https://github.com/kakwa/strangle/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/kakwa/strangle/branch/main/graph/badge.svg)](https://codecov.io/gh/kakwa/strangle)
<img src="ui/public/favicon.svg" alt="Strangle logo" width="160" align="right" />

Strangle is an Ansible control server that keeps your infrastructure in sync with your playbooks.

It provides a sandboxed environment to execute playbooks on a regular schedule, reporting errors and resource changes.

It also comes with other features like `Ansible Facts` recording, `Secret Management`, `Git/Webhook` integration, `Vault/OpenBao` integration or on-demand triggers.

Full documentation is available on [kakwa.github.io/strangle](https://kakwa.github.io/strangle/).

## Screenshots

<p align="center">
  <a href="docs/screenshots/01-dashboard.png"><img src="docs/screenshots/01-dashboard.png" alt="Dashboard" width="49%" /></a>
  <a href="docs/screenshots/02-playbooks.png"><img src="docs/screenshots/02-playbooks.png" alt="Playbooks" width="49%" /></a>
</p>
<p align="center">
  <a href="docs/screenshots/03-hosts.png"><img src="docs/screenshots/03-hosts.png" alt="Hosts" width="32%" /></a>
  <a href="docs/screenshots/04-host-detail.png"><img src="docs/screenshots/04-host-detail.png" alt="Host detail" width="32%" /></a>
  <a href="docs/screenshots/05-run-detail.png"><img src="docs/screenshots/05-run-detail.png" alt="Run detail" width="32%" /></a>
</p>
<p align="center">
  <a href="docs/screenshots/00-login.png"><img src="docs/screenshots/00-login.png" alt="Login" width="49%" /></a>
</p>

## Build

Install build dependencies

```bash
# Debian/Ubuntu
# note: (ansible and python3 are needed at runtime).
sudo apt install ansible build-essential golang-go nodejs npm pkg-config python3 python3-dev
```

Compile `./bin/strangle-server`:

```bash
make build
```

## Run Strangle

1. **Configure the server and projects.**

```bash
# Tweak to your liking the listen address, database DSN, auth, encryption key, ...
vim config/server.yml

# Create a local user (if you keep auth enabled)
./bin/strangle-server user add admin --role admin --password-stdin -s config/server.yml

# Add your Ansible projects dir/git Strangle should manage
vim config/project.yml
```

2. **Add a `strangle.yml` conf to your Ansible project.**
   Each project referenced by `project.yml` needs a `strangle.yml`.
   This file declares how Strangle should run the project's playbooks (inventory, options, schedule, etc).

For example:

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

3. **Start the server.**

```bash
./bin/strangle-server serve -s config/server.yml -p config/project.yml
```

4. **Open Strangle in your browser.** <http://localhost:8080>.

## Running Strangle with Podman Test Stack

For a more prod-like setup, you can use the podman stack used for testing

### 1. Start the dependencies

```bash
apt install podman
make start-deps

# Use `make stop-deps` to tear the stack down.
```

### 2. Build, load test data, and run

```bash
# Build
make build

# Load the test dataset into the local test DB (projects, shared SSH key, demo secret)
go run ./tests/stackload

# Run against the Podman test stack configuration (auth disabled)
./bin/strangle-server serve -s tests/server.yml -p tests/project.yml

# Or with Keycloak (OAuth2/OIDC) login pre-enabled
# (keycloak URL: http://127.0.0.1:10443 admin/admin)
./bin/strangle-server serve -s tests/server-oauth.yml -p tests/project.yml
```

Then sign in at <http://localhost:8080>.

OIDC/Keycloak users:

| Username         | Password         | Strangle role    |
| ---------------- | ---------------- | ---------------- |
| `admin`          | `admin`          | `admin`          |
| `secret-manager` | `secret-manager` | `secret-manager` |
| `user`           | `user`           | `user`           |
| `machine`        | `machine`        | `machine`        |
| `viewer`         | `viewer`         | `viewer`         |
