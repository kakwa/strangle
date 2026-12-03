# Architecture

## Process model

```
strangle-server serve (master)
  ├── config, HTTP server (/api/v1, embedded UI, Swagger)
  ├── project_manager: git-backed projects (clone/pin/sync/reload)
  ├── jobmanager: spawns and supervises worker processes
  └── scheduler + River client: enqueues playbook runs

strangle-server worker --socket ...   (× N, N = workers)
  ├── one embedded CPython + Ansible interpreter
  ├── SSH managers (one per job using the Go-managed transport)
  └── JSON-RPC service on a unix socket
```

The master never executes Ansible. Each worker runs one playbook at a time, so
`workers: N` allows N concurrent runs. The protocol is `net/rpc` with the
standard JSON codec: `Worker.Ping` (health every 10 s) and
`Worker.RunPlaybook`. Two failed pings replace a worker, with exponential
backoff; a slot failing ten times in a row is given up on.

## Jobs and persistence

A job is a (project, playbook) pair with its own cron schedule
(job → project → server fallback). The scheduler enqueues it into the
[River](https://github.com/riverqueue/river) queue (PostgreSQL, or the
experimental SQLite driver for local runs); the master consumes jobs with at
most N concurrent runs. Manual `POST .../runs` endpoints create the same kind
of queued record, optionally with a comment and an Ansible `--limit` host
pattern. River holds queue metadata only — the applier reads the host pattern
from the run record, parses captured output and writes results through `store`
(GORM on PostgreSQL or SQLite).

| Record       | Contents                                                                                               |
| ------------ | ------------------------------------------------------------------------------------------------------ |
| `Run`        | Project, playbook, optional comment and host limit, start/finish, duration, exit code, host counts, full output, playbook-level logs/errors |
| `HostRun`    | Per-run recap: ok/changed/failed/unreachable/skipped/rescued/ignored                                   |
| `TaskResult` | Append-only per-run history of each host × task, with status, diff, error                              |
| `TaskState`  | Latest state per host/task; internal, not exposed through the API                                      |
| `Host`       | Keyed by project + name; `active` tracks disappearance, `facts` holds the last `ansible_facts` snapshot |

The dashboard computes counts from project, host and playbook listings;
there is no aggregate stats endpoint. `housekeeping` prunes finished runs and
hosts absent from the latest inventory snapshot, with per-project overrides
(see [configuration](configuration.md)).

Git-backed projects are pinned to their tracked ref; the project `hook`
re-syncs a checkout (optionally switching branches) and reloads its
`strangle.yml`, which the scheduler picks up within ~10 seconds. With the
Go-managed SSH transport, the worker keeps a connection pool per job scope
(`<project>/<playbook>`), reuses connections across runs and can issue
short-lived user certificates via a local CA or Vault AppRole. See
[git-backed projects](git-projects.md) and [SSH transport](ssh-transport.md).

## Secrets

A playbook declares the secret *names* it needs in `strangle.yml`; only those
names travel the master→worker RPC path (`RunArgs.Secrets`). The **worker** is
the single place where names become values and where values are removed again,
so a secret value never crosses the RPC boundary, never reaches the store, and
never lands in the database.

On each run, `jobworker` resolves the declared names against the project's
stored secrets (a `SecretProvider` keyed by project + name, backed by the same
store handle the worker already opens for SSH keys), writes them to a per-run
0600 temp file, and passes it to Ansible through `--extra-vars @file`. The file
is deleted when the run finishes. If a declared name has no stored value, the
run fails before any task starts.

Ansible receives one `strangle_secrets` dictionary, so a playbook reads
`{{ strangle_secrets.<name> }}`. A value that parses as a JSON object or array
is passed structured; anything else is a raw string.

Because `--diff` is always on and captured output is stored verbatim, the
worker anonymizes every run result before replying: each secret value — and,
for structured values, every string leaf inside them — plus the values in the
secrets' `__old_values__` histories is matched literally, longest first, and
replaced with the fixed `******` mask by the `common/anonymizer` package, in
`DisplayTail`, task diffs and errors, and facts. The reply is what `SaveRun`
persists, so both per-run and latest-state diffs come back clean with no
store-side scrubbing.

## Shutdown

`SIGINT`/`SIGTERM`: stop the scheduler and maintenance loops, drain River
(up to 10 minutes so in-flight runs finish and persist), stop the workers, then
close the store. The HTTP server stops in parallel with a 5-second grace.
Ansible's `TaskQueueManager` replaces process signal handlers during a run, so
the embedded runner refuses its `signal.signal` calls for SIGINT/SIGTERM to keep
Go's handlers in effect. `SIGKILL` aborts a run immediately.
