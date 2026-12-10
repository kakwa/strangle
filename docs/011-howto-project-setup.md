---
id: howto-project-setup
title: 'Set up an Ansible project'
---

# Set up an Ansible project

This guide wires an Ansible project into Strangle: register it in `project.yml`,
then describe how its playbooks run in a `strangle.yml` inside the project.

For the exhaustive key list, see the [project.yml](./023-reference-project-yml.md)
and [strangle.yml](./024-reference-strangle-yml.md) references.

## 1. Register the project

Add the project to `project.yml` (the file passed to `-p`):

```yaml
projects:
  - name: site
    path: ./mysite/
```

- `name` is the identifier used in the API and UI (unique across projects).
- `path` is the project directory; relative paths resolve against `project.yml`.

Each entry points at a directory that must contain a `strangle.yml`.

## 2. Declare the playbooks

Create `strangle.yml` at the root of the Ansible project directory:

```yaml
playbooks:
  - name: hypervisors
    playbook: site.yml
    inventory: inventory/hypervisors.yml
```

Each playbook entry names a job and tells Strangle which playbook and inventory
to run. Paths like `playbook` and `inventory` resolve relative to the project
directory (or `working_dir`, when set).

## 3. Set a schedule and options (optional)

Playbooks run on a cron schedule. A playbook without its own schedule uses the
server default (`schedule` in `server.yml`).

```yaml
# strangle.yml
schedule: '@every 30m' # default for playbooks in this project

playbooks:
  - name: base
    playbook: site.yml
    inventory: inventory/hosts.yml
    schedule: '0 */6 * * *' # overrides the project default
    options:
      user: deploy
      become: true
      check: false
      diff: false
```

Common `options` fields: `user`, `become`, `extra_vars`, `limit`, `tags`,
`skip_tags`, `check`, `diff`. See the
[strangle.yml reference](./024-reference-strangle-yml.md#options) for the
full list.

## 4. Sync a git-backed project (optional)

Instead of a local directory, Strangle can clone and keep a repository in sync.
Set `git.url` and a tracked ref (`branch` or `ref`); Strangle clones into `path`
at startup and on every sync:

```yaml
projects:
  - name: site
    path: ./checkouts/site
    git:
      url: https://git.example.com/infra/site.git
      branch: main
      # token: <token>   # optional, for private HTTPS repos
```

`POST /api/v1/projects/{project}/hook` re-syncs one project (and can switch the
tracked branch with a `branch` field). See the
[project.yml reference](./023-reference-project-yml.md#authority-and-syncing) for details.

## 5. Start (or restart) the server

```sh
./bin/strangle-server serve -s server.yml -p project.yml
```

The registered projects and their playbooks appear in the UI and API. A playbook
runs on its schedule; you can also trigger it on demand from the UI/API.
