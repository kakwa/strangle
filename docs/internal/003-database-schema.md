# 003. Database schema

GORM creates and migrates the schema at startup. PostgreSQL and SQLite are supported. River owns its queue and migration tables (`river_job` etc.); they are not listed here.

## Relationships

```text
projects 1─* hosts 1─* host_runs *─1 runs
    │          │   └─* task_run_results *─1 runs
    │          └─────* task_states
    ├─* runs
    ├─* secrets
    ├─* ssh_keys
    ├─* host_keys
    └─* secret_version_index (logical, project_id)

users 1─* project_members
users *─* groups (through group_users)
api_tokens → one project name (no foreign key)
```

Foreign keys cascade on delete unless noted. Deleting a project removes its hosts, runs, secrets, SSH keys and host-key decisions. `api_tokens` and `project_members` reference project names, not IDs.

## Tables

| Table                  | Key columns                                                                                                                                                                                              | Notes                                                                                 |
| ---------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------- |
| `projects`             | `id`, `name` unique, `path`, `options`, `playbooks`, `settings`, `schedule`                                                                                                                              | `idx_projects_name`.                                                                  |
| `hosts`                | `id`, `project_id`, `name`, `playbook`, `inventory`, `ip`, `user`, `groups`, `first_seen_at`, `last_seen_at`, `last_run_at`, `last_status`, `last_change_at`, `facts`                                    | Unique `(project_id, name, playbook, inventory)`.                                     |
| `runs`                 | `id`, `project_id`, `project`, `playbook`, `started_at`, `finished_at`, `duration_ms`, `exit_code`, `success`, host counts, `state`, `canceled`, `check`, `comment`, `host_limit`, `job_id`, `inventory` | Indexed by project, playbook, state, job and finish time.                             |
| `host_runs`            | `run_id`, `host_id`, `status`, `ok`, `changed`, `failed`, `unreachable`, `skipped`, `rescued`, `ignored`                                                                                                 | Primary key `(run_id, host_id)`.                                                      |
| `task_run_results`     | `id`, `run_id`, `host_id`, `task`, `status`, `diff`, `error`, `finished_at`                                                                                                                              | Append-only; `idx_task_run_results_run_id`.                                           |
| `task_states`          | `id`, `host_id`, `task`, `last_run_id`, `last_run_at`, `last_changed_at`, `last_status`, `last_diff`, `last_error`                                                                                       | Latest state; unique `(host_id, task)`.                                               |
| `secrets`              | `id`, `project_id`, `name`, `type`, `path`, `value`, `created_at`, `updated_at`                                                                                                                          | Unique `(project_id, name)`; `type` is `internal` or `vault`.                         |
| `secret_version_index` | `id`, `uuid` unique, `project_id`, `name`, `created_at`                                                                                                                                                  | UUID → secret lookup; metadata companion is authoritative.                            |
| `ssh_keys`             | `id`, `project_id`, `name`, `private_key`, `passphrase`, `created_at`                                                                                                                                    | Unique `(project_id, name)`; key material always encrypted at rest.                                |
| `host_keys`            | `id`, `project_id`, `host`, `fingerprint`, `public_key`, `status`, `first_seen`                                                                                                                          | Unique `(project_id, host)`; status `pending`, `approved`, `rejected`.                |
| `users`                | `id`, `name` unique, `hash`                                                                                                                                                                              | argon2id PHC hash.                                                                    |
| `groups`               | `id`, `name` unique                                                                                                                                                                                      | Unused by authorization.                                                              |
| `group_users`          | `user_record_id`, `group_id`                                                                                                                                                                             | Primary key `(user_record_id, group_id)`.                                             |
| `project_members`      | `id`, `username`, `project`                                                                                                                                                                              | Unique `(username, project)`. No rows means all authenticated users see all projects. |
| `api_tokens`           | `id`, `owner`, `project`, `name`, `token_hash`, `prefix`, `created_at`, `expires_at`, `last_used_at`                                                                                                     | Unique hash; unique `(owner, project, name)`.                                         |

Reserved secret companions (`__setting__`, `__metadata__`, `__old_values__`) live in `secrets` and are hidden from the normal API. See [secret rotation](005-secret-rotation.md).

## Notes

- SQLite stores booleans as numeric columns; GORM models use `bool`.
- `projects.options`, `projects.playbooks`, `projects.settings` and `hosts.facts` are JSON (`jsonb` on PostgreSQL).
- Migrations are additive at startup; dropping columns or tables is manual.
