---
id: reference-project-yml
title: 'project.yml'
---

# project.yml

The server-wide list of Ansible projects. Each entry points at a directory
that contains a [strangle.yml](./022-reference-strangle-yml.md) with the
project's playbooks.

## Parameters

| Parameter                        | Default                      | Example                                                                                    | Description                                                                                                                           |
| -------------------------------- | ---------------------------- | ------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------- |
| `projects`                       | —                            | see below                                                                                  | (Required) Ordered project list; at least one entry. Legacy `collections:` / `targets:` keys are still accepted, but only one list may be given. |
| `projects[].name`                | —                            | `site`                                                                                     | (Required) Globally unique identifier, used in the API and UI.                                                                       |
| `projects[].path`                | —                            | `/opt/strangle/site`                                                                      | (Required) Project directory containing `strangle.yml`; relative paths resolve against `project.yml`.                                 |
| `projects[].vars`                | `{}`                         | `environment: production`                                                                  | Template variables for the project's `strangle.yml` (see [templating](./022-reference-strangle-yml.md#templating)).                   |
| `projects[].git.url`             | —                            | `https://git.example.com/i/s.git`                                                          | Upstream repository. When set, strangle clones into `path` and keeps the checkout in sync (in-process go-git; no system `git`).       |
| `projects[].git.ref`             | remote default branch        | `release-1.4`                                                                              | Branch, tag or commit to track; takes precedence over `branch`.                                                                       |
| `projects[].git.branch`          | remote default branch `main` | `main`                                                                                     | Shorthand for `ref` when `ref` is unset.                                                                                               |
| `projects[].git.token`           | —                            | `glpat-...`                                                                                | Optional credential embedded in HTTPS clone/fetch URLs.                                                                               |
| `projects[].retention.max_age`   | no limit                     | `720h`                                                                                     | Delete finished runs older than this; `-1h` (any negative) never cleans.                                                              |
| `projects[].retention.max_count` | no limit                     | `1000`                                                                                     | Keep the newest N finished runs; `-1` never cleans.                                                                                   |
| `projects[].host_cleanup.delay`  | server policy                | `720h`                                                                                     | Remove hosts unseen for this long once they leave the inventory; `-1h` (any negative) never cleans.                                   |
| `projects[].ssh_keys`            | —                            | see below                                                                                  | Private keys loaded into the database at startup and offered to workers dialing this project's hosts.                                 |


A project `retention` / `host_cleanup` block replaces the server policy
verbatim: unset limits mean no limit (the server defaults are **not**
inherited), and the maintenance interval is process-wide.

`ssh_keys[]` entries need a unique `name` and exactly one of `private_key`
(inline PEM) or `private_key_file` (relative paths resolve against
`project.yml`), plus an optional `passphrase`. See the
[SSH reference](./023-reference-ssh.md#declaring-keys-in-projectyml).

Vars keys follow `[A-Za-z0-9._-]`; `Name` and `Branch` are reserved.

## Example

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

## Authority and syncing

`project.yml` is authoritative: at startup, projects no longer listed are
removed with their hosts, runs, secrets and keys.

With a `git` block, `POST /api/v1/projects/{project}/hook` re-syncs the
checkout and optionally switches ref; the hook admits the `machine` role, so
a dedicated service account can trigger re-syncs from a CI system:

```sh
curl -X POST localhost:8080/api/v1/projects/site/hook \
  -H "Authorization: Bearer <token>" -d '{"branch": "release-1.4"}'
```

```yaml
auth:
  roles:
    users:
      sync-bot: machine
```

A bad `strangle.yml` in the checkout keeps the previous playbook list and
reports the error; the checkout is not rolled back. The scheduler applies
changes within about 10 seconds.
