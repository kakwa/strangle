# Web UI

React + Mantine single-page app, polled every 10 seconds. When UI
authentication is on, an unauthenticated visit shows a login screen. It can be
forced off with `auth_disable: true` in `server.yml`.

| Route           | View                                                                              |
| --------------- | --------------------------------------------------------------------------------- |
| `/`             | Dashboard: host, playbook and collection counts (derived from listings)           |
| `/hosts`        | Hosts filtered by the selected playbook (kept in the querystring), plus a name filter |
| `/hosts/{host}` | Playbook Runs and Ansible Facts tabs                                              |
| `/playbooks`    | Jobs with last run time and OK/total hosts; names link to hosts and paths show file contents |
| `/tokens`       | Create, inspect and revoke scoped API tokens (ownerless without a user identity)  |
| `/ssh`          | Approve or reject pending SSH host keys                                           |

`make ui-dev` starts Vite on `:5173` and proxies `/api` to the server on `:8080`;
`make ui` produces the production build embedded by `make build`.
