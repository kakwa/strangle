# CLI

`strangle-cli` calls the versioned API under
`/api/v1/projects/{project}`. The project comes from the positional
argument or the `--project` flag.

```sh
strangle-cli run <project>/<playbook> [--comment TEXT] [--check] [--limit HOST]
strangle-cli hosts [project]
strangle-cli host <name> <project> --playbook NAME [--limit N]
strangle-cli hostkeys list <project> --playbook NAME [host]
strangle-cli hostkeys approve <project> <host> --playbook NAME [--fingerprint SHA256:...]
strangle-cli hostkeys reject <project> <host> --playbook NAME
```

`run` also accepts a bare project plus `--playbook`, or a legacy
`<project> <playbook>` pair. `--limit` is an Ansible host pattern: use a single
host name to trigger the playbook only on that host. The host-scoped API
endpoint does the same from its URL path.

`approve` and `reject` also accept `<project>/<playbook>` instead of a bare
project plus `--playbook`, and the fingerprint can be a third argument.

All commands accept `-s/--server-config`, `-c/--project-config`, `--url`,
`--token` and `--json`. By default the URL is derived from `listen_addr` (HTTPS
when TLS is configured) and the token from `auth.cli_token` in `server.yml`;
output is tab-separated unless `--json` is given. On an open server no token is
needed.

User, token and membership administration reads the DSN from `-s`:

```sh
strangle-cli user add <name> --password-stdin
strangle-cli user list
strangle-cli user remove <name>

strangle-cli token create ci --user admin --project edge --ttl 72h
strangle-cli token list [--user admin] [--project edge]
strangle-cli token remove ci --user admin --project edge

strangle-cli project grant alice edge
strangle-cli project revoke alice edge
strangle-cli project list [--user alice]
```

`token create` requires `--user` and `--project`; the raw token is printed
once. `list` accepts optional user/project filters. Once a membership
exists, users only see their own projects; tokens are further restricted to
their own project. See
[configuration](configuration.md#api-tokens) for token details.
