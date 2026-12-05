# Strangle

[![CI](https://github.com/kakwa/strangle/actions/workflows/ci.yml/badge.svg)](https://github.com/kakwa/strangle/actions/workflows/ci.yml)
<img src="assets/strangle_logo.svg" alt="Strangle logo" width="130" align="right" /> 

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
`/api/v1/openapi.json`). Query the demo through the CLI:

```sh
./bin/strangle-cli hosts demo \
  -s config/server.sqlite.yml \
  -c config/project.demo.yml
```

Jobs wait for their first cron tick — 30 seconds with the demo config; there is
no run at startup. `SIGINT`/`SIGTERM` drains in-flight runs before stopping the
workers. River's SQLite driver is experimental; use PostgreSQL for production.

## Develop

TODO
