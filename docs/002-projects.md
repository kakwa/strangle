---
id: projects
title: 'Projects and playbooks'
---

# 002. Projects and playbooks

Two files describe projects:

- `project.yml` — server-wide project list.
- `<project>/strangle.yml` — named playbooks for one project.

## `project.yml`

```yaml
projects:
  - name: site # globally unique
    path: /opt/strangle/site # contains strangle.yml
    vars: # template variables for strangle.yml
      environment: production
    git: # optional upstream
      url: https://git.example.com/infra/site.git
      branch: main # branch, tag or commit
      token: '...' # optional HTTPS credential
    retention: { max_age: 720h, max_count: 1000 }
    host_cleanup: { delay: 720h }
    ssh_keys:
      - name: deploy
        private_key_file: /run/secrets/ssh/id_ed25519
```

Relative `path` and `private_key_file` values resolve against `project.yml`. Retention and cleanup blocks override only the limits/delay; the interval is process-wide. A project block replaces the server policy verbatim: unset limits mean no limit (the server defaults are not inherited), and a negative value (`-1h`, or `-1` for `max_count`) means never clean.

`project.yml` is authoritative: at startup, projects no longer listed are removed with their hosts, runs, secrets and keys. `ssh_keys` is described in [SSH](./003-ssh.md#declaring-keys-in-projectyml).

## `strangle.yml`

```yaml
schedule: '*/5 * * * *' # optional project default
options: # defaults for all jobs
  become: true
playbooks:
  - name: hypervisors
    playbook: hypervisor.yml
    inventory: inventory
    schedule: '0 3 * * 1' # job > project > server
    secrets: [db_creds]
    external_facts: true # inject the project's host facts as external_fact
    options:
      user: kakwa
      become: false
```

`playbook` and `inventory` resolve against `working_dir` (default: project path). Playbook and secret names must match `[A-Za-z0-9._-]`. Jobs wait for their first cron tick; there is no startup run. `--diff` is always passed to Ansible.

`external_facts` opts a job in for cross-host facts: the stored facts of every host of the project are injected as the `external_fact` variable, keyed by host name. See [Facts](./006-facts.md#cross-host-facts-external_facts).

### Schedules

Precedence is **job → project → server**, using [robfig/cron v3](https://github.com/robfig/cron):

```yaml
schedule: '0 3 * * 1'
schedule: '@daily'
schedule: '@every 30m'
```

The server default is `@every 15m`; cron uses the server's local time.

### Run options

Project and job options merge field by field:

| Key                                                                       | Meaning                                    |
| ------------------------------------------------------------------------- | ------------------------------------------ |
| `user`                                                                    | Remote user (`-u`); SSH fallback user.     |
| `connection`                                                              | Connection plugin; default `strangle_ssh`. |
| `become`, `become_method`, `become_user`                                  | Privilege escalation.                      |
| `become_password_file`, `connection_password_file`, `vault_password_file` | Password files.                            |
| `ssh`                                                                     | SSH options; see [SSH](./003-ssh.md).      |

Passwords must come from files because the embedded interpreter cannot answer interactive prompts.

## Git-backed projects

With a `git` block, strangle clones the repository into `path`, pins it to the tracked ref and updates it at startup. Git runs in-process via go-git; no system `git` is invoked.

`POST /api/v1/projects/{project}/hook` re-syncs a checkout and optionally switches ref:

```sh
curl -X POST localhost:8080/api/v1/projects/site/hook \
  -H "Authorization: Bearer <token>" -d '{"branch": "release-1.4"}'
```

The hook admits the machine role in addition to `user` and above, so a dedicated service account (`auth.roles.users` or a group mapping) can trigger re-syncs from a CI system without any other write access:

```yaml
auth:
  roles:
    users:
      sync-bot: machine
```

A bad new `strangle.yml` keeps the old playbook list and reports the error; the checkout is not rolled back. The scheduler applies changes within about 10 seconds.

### Templating

`working_dir`, `playbook`, `inventory` and `schedule` are Go templates:

| Variable        | Value                                    |
| --------------- | ---------------------------------------- |
| `{{ .Branch }}` | tracked ref (git-backed projects)        |
| `{{ .Name }}`   | project name                             |
| `{{ .<var> }}`  | value of a `vars` entry in `project.yml` |

Vars are declared per project in `project.yml` (see above) and available in every `strangle.yml` template of the project:

```yaml
# strangle.yml
inventory: inventories/{{ .Branch }}-{{ .environment }}.ini
```

Unknown variables are a load error. Paths and run options apply immediately. SSH settings are frozen at worker start; changing them requires a master restart.

## Secrets in playbooks

```yaml
playbooks:
  - name: hypervisors
    playbook: hypervisor.yml
    secrets: [db_creds, api_token]
```

The worker resolves values at run time as `{{ strangle_secrets.db_creds }}` and `{{ strangle_secrets.api_token }}`. A missing secret fails the run before any task starts. See [Secrets](./004-secrets.md) and [Vault secrets](./005-secrets-vault.md).
