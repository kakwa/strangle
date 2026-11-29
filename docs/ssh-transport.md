# Go-managed SSH transport

Instead of spawning `ssh`, the worker's Go process can perform all SSH
operations for a job. Connections are created lazily and kept in a pool, so
they are reused across tasks and playbook runs.

Enable it per job in `strangle.yml` (`options.ssh.enabled: true`, or once at the
target level) and mark hosts in the inventory with
`ansible_connection=strangle_ssh` (see `tests/ssh/inventory.ini`). The custom
`strangle_ssh` connection plugin forwards command execution and SFTP to Go.
Each job has its own pool and host-key store, keyed by the scope
`<target>/<playbook name>`.

## Authentication

The first usable method wins:

| Method      | Keys                                                                                                   |
| ----------- | ------------------------------------------------------------------------------------------------------ |
| Private key | `private_key_file`, `private_key_passphrase`; an adjacent `<file>-cert.pub` is picked up automatically |
| SSH agent   | `use_agent: true` (needs `SSH_AUTH_SOCK`)                                                              |
| Password    | `password` (discouraged)                                                                               |

`user` (defaults to the job's `user`) and `port` (default 22) are fallbacks for
values in the inventory.

## Short-lived user certificates

`options.ssh.certificate` replaces a static `-cert.pub` with a user certificate;
this is independent of server host-key verification. `private_key_file` becomes
the subject key, `use_agent` and any adjacent `-cert.pub` are ignored, and the
ttl defaults to `10m` (1m–24h). Certificates are issued on first dial and
reissued before expiry; pooled connections are closed at the refresh deadline,
never interrupting a running task.

```yaml
options:
  ssh:
    enabled: true
    private_key_file: /run/secrets/ssh/id_ed25519
    host_key_policy: api
    certificate:
      backend: internal          # internal | vault
      ttl: 10m
      principals: [deploy]       # the endpoint user is always included
      key_id_prefix: strangle
      internal:
        ca_key_file: /run/secrets/ssh_ca_key
```

The internal backend signs with an unencrypted PEM CA key; keep it outside the
collection. File-based SSH keys and CA files are added to the sandbox's
read-only paths.

Vault signs through the SSH secrets engine using AppRole. Prefer file-based
credentials:

```yaml
    certificate:
      backend: vault
      ttl: 15m
      vault:
        addr: https://vault.example.com
        namespace: team-a        # optional
        mount: ssh               # default ssh
        role: strangle
        auth_mount: approle      # default approle
        role_id_file: /run/secrets/vault_role_id
        secret_id_file: /run/secrets/vault_secret_id
        ca_cert_file: /etc/ssl/vault-ca.pem
```

Inline `role_id`/`secret_id` are accepted. The subject private key never leaves
the process, and the AppRole token is cached until shortly before its lease
expires. SSH options are frozen at worker start, so rotated credentials need a
worker restart.

## Host-key policies

| Policy          | Behavior                                                                                  |
| --------------- | ----------------------------------------------------------------------------------------- |
| `api` (default) | Unknown keys become pending and block the connection; changed keys are queued as rejected |
| `known_hosts`   | Strict check against `known_hosts_file`                                                   |
| `ca`            | Trust host certificates signed by keys in `ca_files`                                      |
| `auto`          | Trust the first key seen, reject later changes                                            |
| `insecure`      | Accept anything (development only)                                                        |

With `api`, approval is scoped to one collection, playbook and host:

```sh
strangle-cli hostkeys list site --playbook prod 10.0.0.9
strangle-cli hostkeys approve site 10.0.0.9 --playbook prod --fingerprint SHA256:...
strangle-cli hostkeys reject site 10.0.0.9 --playbook prod
```

Fingerprints use the OpenSSH `SHA256:` format. The playbook/host endpoints are
documented in the embedded Swagger UI at `/api/docs`.

Per-scope files live in the target directory by default:

| Key                | Default                        | Purpose                                  |
| ------------------ | ------------------------------ | ---------------------------------------- |
| `known_hosts_file` | `strangle.<name>.known_hosts`  | Known hosts, OpenSSH format              |
| `pending_file`     | `strangle.<name>.pending.json` | Keys awaiting approval                   |
| `auto_accept_file` | `strangle.<name>.auto.json`    | Accepted keys                            |
| `ca_files`         | —                              | CA public keys in authorized_keys format |

`<name>` is the job name; set the keys explicitly to share or relocate them.
Connection counters (`active_connections`, `total_dials`) are internal only.
