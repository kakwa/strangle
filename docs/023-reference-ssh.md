---
id: reference-strangle-yml
title: 'strangle.yml'
---

# strangle.yml

The named playbooks of one project. It lives in the project directory that
[project.yml](./021-reference-project-yml.md) points at. Misspelled keys are
rejected (strict decoding).

## Top-level parameters

| Parameter     | Required | Default                          | Example       | Description                                                                                         |
| ------------- | -------- | -------------------------------- | ------------- | --------------------------------------------------------------------------------------------------- |
| `playbooks`   | yes      | —                                | see below     | Non-empty list of named jobs.                                                                       |
| `schedule`    | no       | server `schedule` (`@every 15m`) | `'0 3 * * 1'` | Project default schedule; templated.                                                                |
| `working_dir` | no       | project path                     | `ansible/`    | Directory jobs run from (Ansible resolves `ansible.cfg`, roles and relative paths here); templated. |
| `options`     | no       | —                                | see below     | Defaults merged field by field into every job.                                                      |

Schedules use [robfig/cron v3](https://github.com/robfig/cron) syntax
(`0 3 * * 1`, `@daily`, `@every 30m`) and run in the server's local time.
Precedence is **job → project → server**. Jobs wait for their first cron
tick; there is no startup run.

## `playbooks[]`

| Parameter        | Required | Default            | Example               | Description                                                                                                                                                                 |
| ---------------- | -------- | ------------------ | --------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `name`           | yes      | —                  | `hypervisors`         | Job identifier in the API, UI and run history; `[A-Za-z0-9._-]`, unique per project.                                                                                        |
| `playbook`       | yes      | —                  | ./site.yml`           | Playbook file, relative to `working_dir` (absolute allowed); templated.                                                                                                     |
| `inventory`      | yes      | —                  | `inventory/hosts.yml` | Inventory file or directory, relative to `working_dir`; templated.                                                                                                          |
| `schedule`       | no       | project `schedule` | `'0 3 * * 1'`         | Job schedule; templated.                                                                                                                                                    |
| `secrets`        | no       | `[]`               | `[db_creds]`          | Named secrets injected at run time as `{{ strangle_secrets.<name> }}`; a missing secret fails the run before any task starts. See [Manage secrets](./014-howto-secrets.md). |
| `external_facts` | no       | `false`            | `true`                | Injects the stored facts of every project host as `external_fact`, keyed by host name; see [Facts](./025-reference-facts.md#cross-host-facts-external_facts).               |
| `options`        | no       | —                  | see below             | Per-job overrides merged over the project `options`.                                                                                                                        |

## `options`

Project and job options merge field by field; a nested block replaces only
the fields it names.

| Key                                                                       | Default         | Example                  | Description                                                                                                                                                       |
| ------------------------------------------------------------------------- | --------------- | ------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `user`                                                                    | —               | `deploy`                 | Remote user (`-u`); also the SSH fallback user.                                                                                                                   |
| `connection`                                                              | `strangle_ssh`  | `local`                  | Ansible connection plugin, passed through as-is.                                                                                                                  |
| `become`                                                                  | `false`         | `true`                   | Privilege escalation (`-b`).                                                                                                                                      |
| `become_method`                                                           | Ansible default | `sudo`                   | Escalation method.                                                                                                                                                |
| `become_user`                                                             | remote user     | `root`                   | Account to escalate to.                                                                                                                                           |
| `become_password_file`, `connection_password_file`, `vault_password_file` | —               | `/run/secrets/become_pw` | Password files; the embedded interpreter cannot answer interactive prompts, so passwords must come from files.                                                    |
| `ssh`                                                                     | see below       |                          | SSH transport options: user, port (`22`), key sources, agent, host-key policy (`api`), short-lived certificates. See the [SSH reference](./023-reference-ssh.md). |

`--diff` is always passed to Ansible.

## Templating

`working_dir`, `playbook`, `inventory` and `schedule` are Go templates:

| Variable        | Value                                              |
| --------------- | -------------------------------------------------- |
| `{{ .Branch }}` | tracked ref (git-backed projects; empty otherwise) |
| `{{ .Name }}`   | project name                                       |
| `{{ .<var> }}`  | value of a `vars` entry in `project.yml`           |

```yaml
# strangle.yml
inventory: inventories/{{ .Branch }}-{{ .environment }}.ini
```

Unknown variables are a load error. Paths and run options apply immediately;
SSH settings are frozen at worker start, so changing them requires a master
restart.
