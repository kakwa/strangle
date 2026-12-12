---
id: reference-ssh
title: 'SSH reference'
---

# SSH reference

The `strangle_ssh` transport options and host-key policies; for the setups,
see the [SSH overview](./106-howto-ssh.md) and
[SSH host keys](./106-howto-ssh-host-keys.md).

## SSH options

| Parameter                | Default                                         | Example                       | Description                                                                                    |
| ------------------------ | ----------------------------------------------- | ----------------------------- | ---------------------------------------------------------------------------------------------- |
| `user`                   | `options.user`                                  | `deploy`                      | Fallback user.                                                                                 |
| `port`                   | `22`                                            | `2222`                        | Fallback port.                                                                                 |
| `private_key_file`       | —                                               | `/run/secrets/ssh/id_ed25519` | PEM/OpenSSH private key. An adjacent `-cert.pub` is used when certificates are not configured. |
| `private_key_passphrase` | —                                               | `<passphrase>`                | Key passphrase.                                                                                |
| `use_agent`              | `false`                                         | `true`                        | Use `SSH_AUTH_SOCK` keys.                                                                      |
| `password`               | —                                               | `<password>`                  | Password authentication fallback (discouraged).                                                |
| `host_key_policy`        | `api`                                           | `ca`                          | `api`, `known_hosts`, `ca`, `auto` or `insecure`.                                              |
| `known_hosts_file`       | `strangle.<name>.known_hosts` under the project | `/etc/strangle/known_hosts`   | OpenSSH known-hosts file for the `known_hosts` policy.                                         |
| `ca_files`               | `[]`                                            | `[/run/secrets/host_ca.pub]`  | CA public keys (authorized_keys format) for the `ca` policy.                                   |
| `certificate`            | `null`                                          | —                             | Short-lived user certificate configuration.                                                    |

## Example

An exhaustive sample `strangle.yml` showing every SSH transport option. `options.ssh`
can be set at the project level and overridden per playbook under `playbooks[].options.ssh`:

```yaml
# strangle.yml
options:
  ssh:
    # -- Authentication ------------------------------------------------------
    # Static key (used when no certificate is configured).
    private_key_file: /run/secrets/ssh/id_ed25519
    private_key_passphrase: '<passphrase>' # optional; omitted for unencrypted keys
    use_agent: false # true: use keys from SSH_AUTH_SOCK
    password: '<password>' # password fallback; discouraged, prefer keys/certificates

    # -- Connection defaults -------------------------------------------------
    user: deploy # fallback SSH user
    port: 22 # fallback SSH port

    # -- Host-key verification -----------------------------------------------
    host_key_policy: ca # api | known_hosts | ca | auto | insecure
    known_hosts_file: /etc/strangle/known_hosts # used by the known_hosts policy
    ca_files: # used by the ca policy (CA public keys, authorized_keys format)
      - /run/secrets/ssh_host_ca.pub

    # -- Short-lived user certificates ---------------------------------------
    # When set, strangle issues a short-lived certificate on dial instead of
    # sending the static key. Pick exactly one backend.
    certificate:
      backend: internal # internal | vault
      ttl: 15m
      principals:
        - deploy
        - infra
      key_id_prefix: strangle

      # Backend A: sign locally with a CA private key.
      internal:
        ca_key_file: /run/secrets/ssh/user_ca

      # Backend B: sign with Vault's SSH secrets engine.
      # vault:
      #   addr: https://vault.example.com:8200
      #   namespace: admin               # optional Vault namespace
      #   mount: ssh-client-signer       # secrets engine mount
      #   role: deployer
      #   auth_mount: approle            # auth method mount
      #   role_id_file: /run/secrets/vault/role_id    # preferred over role_id
      #   secret_id_file: /run/secrets/vault/secret_id # preferred over secret_id
      #   ca_cert_file: /etc/ssl/certs/vault-ca.pem   # optional TLS CA for Vault

playbooks:
  - name: base
    playbook: site.yml
    inventory: inventory/hosts.yml
    options:
      ssh:
        # Per-playbook overrides merge over the project defaults above.
        host_key_policy: known_hosts
        certificate:
          backend: vault
          ttl: 5m
          principals: [deploy]
          vault:
            addr: https://vault.example.com:8200
            mount: ssh-client-signer
            role: deployer
            auth_mount: approle
            role_id_file: /run/secrets/vault/role_id
            secret_id_file: /run/secrets/vault/secret_id
```

Notes:

- `enabled` is accepted but ignored: every playbook always runs through the
  `strangle_ssh` connection.
- Use either a static key (`private_key_file`/`use_agent`/`password`) or a
  `certificate` block, not both.
- For the Vault backend, prefer `role_id_file`/`secret_id_file` (e.g. mounted
  AppRole secrets) over inline `role_id`/`secret_id`.

## Host-key policies

| Policy          | Behavior                                                                         |
| --------------- | -------------------------------------------------------------------------------- |
| `api` (default) | Unknown keys become pending and block the connection; changed keys are rejected. |
| `known_hosts`   | Strict check against `known_hosts_file`.                                         |
| `ca`            | Trust host certificates signed by `ca_files`.                                    |
| `auto`          | Trust the first key, reject later changes.                                       |
| `insecure`      | Accept anything; development only.                                               |
