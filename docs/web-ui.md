# Web UI

React + Mantine single-page app, polled every 10 seconds. When UI
authentication is on, an unauthenticated visit shows a login screen. It can be
forced off with `auth_disable: true` in `server.yml`.

| Route           | View                                                                              |
| --------------- | --------------------------------------------------------------------------------- |
| `/`             | Dashboard: host, playbook and collection counts (derived from listings)           |
| `/hosts`        | Hosts filtered by the selected playbook (kept in the querystring), plus a name filter |
| `/hosts/{host}` | Playbook Runs and Ansible Facts tabs; run links open task details                 |
| `/playbooks`    | Jobs with last run time and OK/total hosts; names link to hosts, runs link to task details, and each job has a Run button |
| `/runs/{run}`   | Detail of one scoped run: metadata, playbook logs and per-task results            |
| `/tokens`       | Create, inspect and revoke scoped API tokens (ownerless without a user identity)  |
| `/ssh`          | Approve or reject pending SSH host keys                                           |

The Playbooks page has a Run button for each playbook; the host page has a
"Run on this host" button for its selected playbook. Both accept an optional
comment and call the versioned `POST .../runs` endpoints. Run IDs link to
`/runs/{run}`, which keeps the org/collection/playbook (and host, for a
host-scoped run) in the querystring so the screen is bookmarkable.

`make ui-dev` starts Vite on `:5173` and proxies `/api` to the server on `:8080`;
`make ui` produces the production build embedded by `make build`.
