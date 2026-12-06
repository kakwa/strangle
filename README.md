# Strangle

[![CI](https://github.com/kakwa/strangle/actions/workflows/ci.yml/badge.svg)](https://github.com/kakwa/strangle/actions/workflows/ci.yml)
<img src="assets/strangle_logo.svg" alt="Strangle logo" width="160" align="right" /> 

Strangle is an Ansible Master Server ensuring your infrastructure is in sync
with your Ansible playbooks.

It provides a sandboxed environment to run these playbooks periodically and report the changes.

It also provides other goodies like:
* Ansible facts recording
* Secrets Management
* Git & Webhook integration
* Vault integration
* One demand triggers

Full documentation: [docs/](docs/README.md).

## Build

On Debian/Ubuntu, install the build dependencies:

```sh
sudo apt install \
  ansible build-essential golang-go nodejs npm pkg-config python3 python3-dev
```

Also requires Go with cgo enabled, Node.js and Ansible importable from that
Python. The Makefile provides a `PKG_CONFIG` wrapper for cpy/v3's
`python-3.12-embed` lookup, so use `make` rather than plain `go build`/`go test`.
If your distribution's Go or Node.js is older than the versions in `go.mod` and
`ui/package.json`, install newer ones from upstream.

```sh
make build    # regenerates OpenAPI, builds the UI, then both binaries
```

The UI is embedded in `bin/strangle-server` (`go:embed`); no `ui/dist` is needed
at runtime. `make ui` builds only the UI, `make swag` regenerates the OpenAPI
document.

## Run (demo)

The included SQLite configuration needs no database server. The demo project in
`tests/demo` applies a dummy debug playbook to `localhost`:

```sh
./bin/strangle-server serve \
  -s config/server.sqlite.yml \
  -c config/project.demo.yml
```

Open <http://localhost:8080> for the web UI; the API reference is the embedded
Swagger UI at <http://localhost:8080/api/docs> (OpenAPI JSON at
`/api/v1/openapi.json`). Query the demo through the API:

```sh
curl http://localhost:8080/api/v1/projects/demo/hosts
```

Jobs wait for their first cron tick — 30 seconds with the demo config; there is
no run at startup. `SIGINT`/`SIGTERM` drains in-flight runs before stopping the
workers. River's SQLite driver is experimental; use PostgreSQL for production.

## Develop

Use `make` rather than plain `go build`/`go test` — the Makefile exports the `PKG_CONFIG` wrapper that `cpy/v3` needs to find the embedded CPython.

```sh
make build        # OpenAPI + UI + both binaries into bin/
make test         # unit and integration tests (SQLite)
make coverage     # coverage profile + summary
make vet lint     # static analysis (go vet + golangci-lint)
make vulncheck    # dependency vulnerability scan (needs network)
make swag         # regenerate the OpenAPI document
make swag-check   # fail if the checked-in OpenAPI is stale
```

### Web UI

`make ui` builds the production UI into `ui/dist`, which is embedded into the
server binary at compile time. For development:

```sh
make ui-dev   # Vite on :5173, proxying /api to :8080
```

See [docs/008-web-ui.md](docs/008-web-ui.md) for the screens.

### Integration stack

`make start-deps` brings up Vault, PostgreSQL, LDAP, Keycloak and four SSH
nodes, and prints the Vault AppRole credentials. `make stop-deps` tears it down.
The `tests/` directory has a self-contained stack that runs real playbook runs
against the simulated nodes — see [tests/README.md](tests/README.md) and
[docker-compose/README.md](docker-compose/README.md).
