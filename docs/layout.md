# Code layout

Go follows an MVC-style split: `api` is the HTTP view, `controller` holds the
application services, `model` holds domain data and persistence. Built UI assets
are embedded into the server binary.

```
cmd/strangle-server/ server entrypoint, worker subcommand, graceful shutdown
cmd/strangle-cli/    API client and account/token/access commands
api/                 Echo transport, auth middleware, routes, generated OpenAPI
controller/
  ansible_playbook_wrapper/  embedded CPython runner, parser, result recording
  collection_manager/        git-backed targets (go-git, no system git binary)
  housekeeping/              run retention and stale-host cleanup
  jobmanager/                worker pool: spawn, supervise, dispatch
  jobqueue/                  cron schedules and River queue (PostgreSQL/SQLite)
  jobworker/                 worker-side JSON-RPC service
  ssh/                       Go-managed SSH connections and host-key policies
common/
  auth/                accounts, sessions, scoped tokens, collection access
  jobprotocol/         master/worker JSON-RPC messages
  logging/             zap logger
  sandboxing/          Landlock worker isolation
model/               GORM store (PostgreSQL/SQLite) and shared value types
config/              YAML loading (cfg) and the sample server.yml/collection.yml
ui/                  React + Mantine frontend (Vite, embedded with go:embed)
tests/
  integration/       DB, API, queue and Ansible suites
  testutil/, seed/   test helpers and deterministic dataset generator
  config/            documented per-target reference configuration
  demo/, ssh/        local and SSH playbook examples
  sandbox/validate/  Landlock isolation validation collection
```
