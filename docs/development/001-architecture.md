---
id: dev-architecture
title: 'Architecture'
slug: /development/architecture
---

# 001. Architecture

## Process model

```text
strangle-server serve (master)
  ├── config, HTTP (/api/v1, UI, Swagger)
  ├── project_manager: git checkout/sync/reload
  ├── jobmanager: worker supervision
  ├── housekeeping: retention, host cleanup, rotation
  └── scheduler + River client

strangle-server worker --socket ...   (× workers per project)
  ├── embedded CPython + Ansible
  ├── SSH managers (one per playbook scope)
  └── JSON-RPC over a unix socket
```

The master never runs Ansible. Each worker runs one playbook at a time, so `workers: N` allows N concurrent runs per project. The protocol is `net/rpc` JSON: `Worker.Ping` every 10 seconds and `Worker.RunPlaybook`. Two failed pings replace a worker with exponential backoff; ten consecutive failures abandon the slot. Sandboxed workers are pinned to their project.

## Jobs and persistence

A job is a `(project, playbook)` pair with cron precedence **job → project → server**. The scheduler enqueues it in [River](https://github.com/riverqueue/river); the master consumes at most N runs per project. Manual `POST .../runs` requests create the same queued record with an optional comment and `--limit`. River stores queue metadata only; the applier reads the host pattern from the run record, parses output and writes results through `store` (GORM).

| Record       | Contents                                                                     |
| ------------ | ---------------------------------------------------------------------------- |
| `Run`        | Project, playbook, comment, host limit, times, exit code, host counts, state |
| `HostRun`    | Per-run recap counts                                                         |
| `TaskResult` | Append-only per-run host × task history                                      |
| `TaskState`  | Latest state per host/task; internal                                         |
| `Host`       | Project/name/playbook/inventory identity, last status, latest facts          |

Housekeeping prunes finished runs and stale hosts with per-project overrides. Git hooks re-sync a checkout and reload `strangle.yml`; the scheduler picks changes up in about 10 seconds. SSH managers pool connections per playbook scope across runs.

## Secrets

Only secret names cross the master→worker RPC path. The worker resolves them from the project's store or Vault, writes a per-run `0600` extra-vars file, passes it to Ansible and deletes it. A missing name fails the run before any task starts. Ansible receives one `strangle_secrets` dictionary; JSON objects/arrays are passed structured.

Because `--diff` is always on, the worker anonymizes each secret value, each string leaf of structured values and previous values from `__old_values__` before replying. Masking covers task diffs/errors, facts and the 4 KiB failure tail; the full transcript is never retained. Internal secret values are always encrypted at rest (see [Encryption at rest](../007-encryption-at-rest.md)); vault secrets keep only their path.

## Shutdown

`SIGINT`/`SIGTERM` stops the scheduler and maintenance loops, drains River for up to 10 minutes, stops workers, then closes the store. HTTP stops in parallel with a 5-second grace. The embedded runner blocks Ansible's SIGINT/SIGTERM handler replacement so Go keeps control. `SIGKILL` aborts immediately.
