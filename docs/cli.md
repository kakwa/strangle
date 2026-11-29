# CLI

`strangle-cli` calls the versioned API under
`/api/v1/orgs/{org}/collections/{collection}`. The org comes from
`collection.yml` (default `default`) or `--org`.

```sh
strangle-cli run <target>/<playbook> [--comment TEXT] [--check] [--limit HOST]
strangle-cli hosts [target]
strangle-cli host <name> <target> --playbook NAME [--limit N]
strangle-cli hostkeys list <target> --playbook NAME [host]
strangle-cli hostkeys approve <target> <host> --playbook NAME [--fingerprint SHA256:...]
strangle-cli hostkeys reject <target> <host> --playbook NAME
```

`run` also accepts a bare target plus `--playbook`, or a legacy
`<target> <playbook>` pair. `--limit` is an Ansible host pattern: use a single
host name to trigger the playbook only on that host. The host-scoped API
endpoint does the same from its URL path.

`approve` and `reject` also accept `<target>/<playbook>` instead of a bare
target plus `--playbook`, and the fingerprint can be a third argument.

All commands accept `-s/--server-config`, `-c/--collection-config`, `--url`,
`--token` and `--json`. By default the URL is derived from `listen_addr` (HTTPS
when TLS is configured) and the token from `auth.cli_token` in `server.yml`;
output is tab-separated unless `--json` is given. On an open server no token is
needed.

User, token and membership administration reads the DSN from `-s`:

```sh
strangle-cli user add <name> --password-stdin
strangle-cli user list
strangle-cli user remove <name>

strangle-cli token create ci --user admin --org lab --collection edge --ttl 72h
strangle-cli token list [--user admin] [--org lab] [--collection edge]
strangle-cli token remove ci --user admin [--org lab] [--collection edge]

strangle-cli collection grant alice lab edge
strangle-cli collection revoke alice lab edge
strangle-cli collection list [--user alice]
```

`token create` requires `--user`, `--org` and `--collection`; the raw token is
printed once. `list`/`remove` accept optional org/collection filters. Once a
membership exists, users only see their own collections; tokens are further
restricted to their own org/collection pair. See
[configuration](configuration.md#api-tokens) for token details.
