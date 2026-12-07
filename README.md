# Strangle

[![CI](https://github.com/kakwa/strangle/actions/workflows/ci.yml/badge.svg)](https://github.com/kakwa/strangle/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/kakwa/strangle/branch/main/graph/badge.svg)](https://codecov.io/gh/kakwa/strangle)
<img src="ui/public/assets/strangle_logo.svg" alt="Strangle logo" width="160" align="right" /> 

Strangle is an Ansible control server that keeps your infrastructure in sync with your playbooks.

It provides a sandboxed environment to execute playbooks on a regular schedule, reporting errors and resource changes.

It also comes with other features like `Ansible Facts` recording, `Secret Management`, `Git/Webhook` integration, `Vault/OpenBao` integration or on-demand triggers.

Full documentation: [docs/](docs/README.md).

## Geting Started

Here how to run Strangle on a simulated stack using Podman.

### 1. Install the dependencies

```sh
sudo apt install \
  ansible build-essential golang-go nodejs npm pkg-config podman python3 python3-dev
```

### 2. Start the dependencies

Brings up Vault, PostgreSQL, LDAP, Keycloak and four simulated SSH nodes:
```sh
make start-deps
```

Use `make stop-deps` tears them down.

### 3. Build and run strangle

```sh
# Build
make build
# Run
./bin/strangle-server serve
```

Open <http://localhost:8080>
