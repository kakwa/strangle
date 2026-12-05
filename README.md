<p align="center">
  <img src="assets/strangle_logo.svg" alt="Strangle logo" width="180" />
</p>

# strangle

[![CI](https://github.com/kakwa/strangle/actions/workflows/ci.yml/badge.svg)](https://github.com/kakwa/strangle/actions/workflows/ci.yml)

Strangle applies Ansible playbooks on a schedule and reports the results through
an HTTP API and a web UI. Playbooks run inside Go worker processes with an
embedded CPython interpreter ([cpy/v3](https://pkg.go.dev/go.nhat.io/cpy/v3));
no `ansible-playbook` process is spawned.

Every run is persisted with its per-host recap and per-task status, diff and
error. Projects can be git-backed and re-synced through a webhook, and SSH
connections can be handled by Go instead of the `ssh` binary.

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

```sh
make build          # all binaries (also used by CI)
make test           # go test ./...; PostgreSQL suites need STRANGLE_TEST_DSN
make coverage       # -coverpkg=./..., writes coverage.out and coverage.html
make lint           # golangci-lint (also: make vet, make vulncheck)
make ui-dev         # Vite dev server on :5173, proxies /api to :8080
```

For UI work against a realistic dataset, use the deterministic generator
([tests/seed/README.md](tests/seed/README.md)):

```sh
go run ./tests/seed \
  -dsn /tmp/strangle-seed.db \
  -config-dir /tmp/strangle-seed

# Start server with the generated SQLite config
go run ./cmd/strangle-server serve \
  -s /tmp/strangle-seed/server.yml \
  -c /tmp/strangle-seed/project.yml
```

Always start with the generated config: server startup removes database
projects that are absent from `project.yml`.
