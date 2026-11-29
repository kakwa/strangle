# Web UI

React + Mantine single-page app, polled every 10 seconds. When UI
authentication is on, an unauthenticated visit shows a login screen.

| Route           | View                                                                    |
| --------------- | ----------------------------------------------------------------------- |
| `/`             | Dashboard: host, playbook and collection counts (derived from listings) |
| `/hosts`        | Hosts with last status and disappearance state, with a name filter      |
| `/hosts/{host}` | Latest Ansible facts and the host's recent runs in a playbook           |
| `/playbooks`    | Jobs with their last outcome and recent runs' playbook logs/errors      |
| `/tokens`       | Create, inspect and revoke the user's scoped API tokens                 |
| `/ssh`          | Approve or reject pending SSH host keys                                 |

`make ui-dev` starts Vite on `:5173` and proxies `/api` to the server on `:8080`;
`make ui` produces the production build embedded by `make build`.
