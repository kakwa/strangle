# 008. Web UI

React + Mantine single-page app, polled every 10 seconds. Authentication is on unless `auth_disable: true` forces it off; without it, at least one login backend must be enabled or the server refuses to start. When it is on, unauthenticated visits show the local login screen.

| Route           | View                                     |
| --------------- | ---------------------------------------- |
| `/`             | Dashboard counts.                        |
| `/hosts`        | Hosts by playbook, name and group; filterable by group. |
| `/hosts/{host}` | Playbook runs and Ansible facts.         |
| `/playbooks`    | Jobs, last run, host counts, Run button. |
| `/runs/{run}`   | Run metadata, logs and task results.     |
| `/tokens`       | Create/inspect/revoke API tokens.        |
| `/ssh`          | Approve or reject SSH host keys.         |

Playbook and host pages have Run buttons that accept an optional comment. Run IDs link to `/runs/{run}` with project/playbook (and host when scoped) in the query string.

`make ui-dev` runs Vite on `:5173` and proxies `/api` to `:8080`; `make ui` builds the embedded production UI.
