# Git-backed collections

A target with a `git` block in `collection.yml` is git-backed: strangle owns
the checkout and keeps it pinned to a tracked ref.

```yaml
collections:
  - name: site
    path: /opt/strangle/site
    git:
      url: https://git.example.com/infra/site.git
      branch: main            # branch, tag or commit (`ref` also accepted)
      token: "..."            # optional HTTPS credential
```

All git operations are in-process ([go-git](https://github.com/go-git/go-git));
no system `git` binary is invoked.

## Startup and sync

At startup the master clones or updates each checkout to its tracked ref, then
loads its `strangle.yml`. One failed target does not stop the others.

`POST /api/v1/orgs/{org}/collections/{collection}/hook` re-syncs a checkout;
an optional `{"branch": "..."}` body switches the tracked ref first. The
request accepts a UI session, a user token scoped to that collection, or the
static `auth.token` (hook only). See the embedded Swagger UI at `/api/docs` for
the request and response schema.

```sh
curl -X POST localhost:8080/api/v1/orgs/default/collections/site/hook \
  -H "X-Strangle-Token: <token>" -d '{"branch": "release-1.4"}'
```

A bad `strangle.yml` in the new checkout keeps the old playbook list and
reports the error; the checkout is not rolled back. The scheduler reconciles
its jobs within ~10 seconds, so new playbooks and schedules take effect
without a restart.

## Branch templating

In a git-backed target's `strangle.yml`, `working_dir`, `playbook`, `inventory`
and `schedule` are Go templates:

| Variable        | Value                               |
| --------------- | ----------------------------------- |
| `{{ .Branch }}` | tracked ref (branch, tag or commit) |
| `{{ .Name }}`   | target name                         |

```yaml
playbooks:
  - name: site
    playbook: playbooks/site.yml
    inventory: inventories/{{ .Branch }}.ini
```

Paths and run options of existing scopes apply immediately. SSH settings
(`options.ssh`) are frozen when a worker starts: new scopes or changed
credentials/policies need a worker restart (i.e. a master restart).
