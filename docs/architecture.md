# Architecture

## Process model

```
strangle-server serve (master)
  ├── config, HTTP server (/api/v1, embedded UI, Swagger)
  ├── collection_manager: git-backed targets (clone/pin/sync/reload)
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

A job is a (target, playbook) pair with its own cron schedule
(job → target → server fallback). The scheduler enqueues it into the
[River](https://github.com/riverqueue/river) queue (PostgreSQL, or the
experimental SQLite driver for local runs); the master consumes jobs with at
most N concurrent runs. Manual `POST .../runs` endpoints create the same kind
of queued record, optionally with a comment and an Ansible `--limit` host
pattern. River holds queue metadata only — the applier reads the host pattern
from the run record, parses captured output and writes results through `store`
(GORM on PostgreSQL or SQLite).

| Record       | Contents                                                                                               |
| ------------ | ------------------------------------------------------------------------------------------------------ |
| `Run`        | Target, playbook, optional comment and host limit, start/finish, duration, exit code, host counts, full output, playbook-level logs/errors |
| `HostRun`    | Per-run recap: ok/changed/failed/unreachable/skipped/rescued/ignored                                   |
| `TaskResult` | Append-only per-run history of each host × task, with status, diff, error                              |
| `TaskState`  | Latest state per host/task; internal, not exposed through the API                                      |
| `Host`       | Keyed by target + name; `active` tracks disappearance, `facts` holds the last `ansible_facts` snapshot |

The dashboard computes counts from collection, host and playbook listings;
there is no aggregate stats endpoint. `housekeeping` prunes finished runs and
hosts absent from the latest inventory snapshot, with per-collection overrides
(see [configuration](configuration.md)).

Git-backed targets are pinned to their tracked ref; the collection `hook`
re-syncs a checkout (optionally switching branches) and reloads its
`strangle.yml`, which the scheduler picks up within ~10 seconds. With the
Go-managed SSH transport, the worker keeps a connection pool per job scope
(`<target>/<playbook>`), reuses connections across runs and can issue
short-lived user certificates via a local CA or Vault AppRole. See
[git-backed collections](git-collections.md) and [SSH transport](ssh-transport.md).

## Shutdown

`SIGINT`/`SIGTERM`: stop the scheduler and maintenance loops, drain River
(up to 10 minutes so in-flight runs finish and persist), stop the workers, then
close the store. The HTTP server stops in parallel with a 5-second grace.
Ansible's `TaskQueueManager` replaces process signal handlers during a run, so
the embedded runner refuses its `signal.signal` calls for SIGINT/SIGTERM to keep
Go's handlers in effect. `SIGKILL` aborts a run immediately.
