---
id: howto-ssh
title: 'Set up SSH'
---

# Set up SSH

Every playbook uses `strangle_ssh`, the built-in Go SSH transport; no `ssh`,
`sftp` or `rsync` binary is spawned. Connections are lazy and pooled per
playbook scope, so they are reused across tasks and runs. This guide covers
the day-to-day setups: keys, host-key trust, short-lived certificates and
bootstrapping new hosts. The full option set is in the
[SSH options reference](./023-reference-ssh.md).

## 1. Give the transport a key

A playbook combines static options (`private_key_file`, `use_agent`,
`password`) and private keys stored for the project in the database. Static
and agent keys are offered as public-key methods; `password` is a fallback.

Declare the project's keys in `project.yml` — they are loaded into the database
at startup and offered to workers dialing the project's hosts:

```yaml
projects:
  - name: site
    path: /opt/strangle/site
    ssh_keys:
      - name: deploy
        private_key_file: /run/secrets/ssh/id_ed25519
        passphrase: '' # optional
      - name: backup
        private_key: |
          -----BEGIN OPENSSH PRIVATE KEY-----
          ...
          -----END OPENSSH PRIVATE KEY-----
```

Each entry needs a unique `name` and exactly one of `private_key` or
`private_key_file`. Relative paths resolve against `project.yml`.
`project.yml` overwrites declared keys at startup; keys added through the API
or UI are left alone.

Keys can also be managed at runtime, per project:

```text
GET    /api/v1/projects/{project}/ssh-keys
POST   /api/v1/projects/{project}/ssh-keys
DELETE /api/v1/projects/{project}/ssh-keys/{name}
```

Then point the playbook at what to use:

```yaml
options:
  ssh:
    user: deploy
    port: 22
    private_key_file: /run/secrets/ssh/id_ed25519
    # or: use_agent: true — keys from SSH_AUTH_SOCK
```

## 2. Decide how host keys are trusted

The `host_key_policy` option decides what happens when a host's key is
unknown or changes:

| Policy          | Behavior                                                                         |
| --------------- | -------------------------------------------------------------------------------- |
| `api` (default) | Unknown keys become pending and block the connection; changed keys are rejected. |
| `known_hosts`   | Strict check against `known_hosts_file`.                                         |
| `ca`            | Trust host certificates signed by `ca_files`.                                    |
| `auto`          | Trust the first key, reject later changes.                                       |
| `insecure`      | Accept anything; development only.                                               |

With the default `api` policy, approve pending keys in the UI or through the
API:

```text
GET   /api/v1/projects/{project}/hostkeys
PATCH /api/v1/projects/{project}/hosts/{host}
```

The PATCH body is JSON Patch; set `status` to `approved` or `rejected`. An
optional `fingerprint` must match the pending key. Trust is stored per project
and shared by all its playbooks.

For fleet-scale trust without per-host approvals, use the `ca` policy with
host certificates (step 4 below covers a bootstrap that sets this up).

## 3. Issue short-lived user certificates

`options.ssh.certificate` issues a user certificate instead of using a static
`-cert.pub`:

- `private_key_file` is the subject key; `use_agent` is rejected and an
  adjacent `-cert.pub` is ignored.
- `ttl` defaults to `10m` and must be between `1m` and `24h`.
- Certificates are issued on first dial and reissued before expiry. Pooled
  connections close at the refresh deadline, never during a task.
- The endpoint user is always a principal.

With your own CA key:

```yaml
options:
  ssh:
    private_key_file: /run/secrets/ssh/id_ed25519
    certificate:
      backend: internal
      ttl: 10m
      principals: [deploy]
      key_id_prefix: strangle
      internal:
        ca_key_file: /run/secrets/ssh_ca_key
```

The CA key must be unencrypted PEM and readable by the worker; keep it outside
the project.

Or have Vault/OpenBao sign for you:

```yaml
options:
  ssh:
    private_key_file: /run/secrets/ssh/id_ed25519
    certificate:
      backend: vault
      ttl: 15m
      vault:
        addr: https://vault.example.com
        namespace: team-a # optional
        mount: ssh # default ssh
        role: strangle
        auth_mount: approle # default approle
        role_id_file: /run/secrets/vault_role_id
        secret_id_file: /run/secrets/vault_secret_id
        ca_cert_file: /etc/ssl/vault-ca.pem
```

Inline `role_id`/`secret_id` work, but files are preferable. The subject key
never leaves the process; the AppRole token is cached until shortly before
expiry. The server-level `vault` block for secrets is separate; see
[Vault secrets](./017-howto-vault-secrets.md).

## 4. Bootstrap new hosts with cloud-init

New hosts can come up ready for the `ca` host-key policy and short-lived user
certificates with a single cloud-init run. On first boot:

1. **Signed host key** — the distribution's host key is signed with the host
   CA, and sshd presents the host certificate.
2. **Deploy key** — the deploy public key lands in the `deploy` user's
   `authorized_keys`.
3. **User CA** — sshd is configured to accept user certificates signed by the
   user CA.

Two separate CAs are involved:

- The **host CA** signs host keys. The host keeps its private key; strangle
  trusts its public key through `ca_files` — see
  [step 2](#2-decide-how-host-keys-are-trusted).
- The **user CA** signs strangle's user certificates. Strangle keeps its
  private key — see [step 3](#3-issue-short-lived-user-certificates); the host
  trusts its public key through `TrustedUserCAKeys`.

Generate both once, out of band:

```sh
# host CA: private key -> hosts, public key -> strangle ca_files
ssh-keygen -t ed25519 -N '' -C strangle-host-ca -f ssh-host-ca
# user CA: private key -> strangle certificate backend, public key -> hosts
ssh-keygen -t ed25519 -N '' -C strangle-user-ca -f ssh-user-ca
# deploy key: first access and the non-certificate fallback
ssh-keygen -t ed25519 -N '' -C strangle-deploy -f deploy
```

Example cloud-config:

```yaml
#cloud-config
# Strangle host bootstrap (first boot):
#   1. sign the host key with the host CA; sshd presents the host certificate
#   2. add the deploy public key to the deploy user
#   3. sshd accepts user certificates signed by the user CA
#
# Inject the key material through your own channel (NoCloud seed, cloud-init
# secrets, image baking); never commit it to a repository.

users:
  # 2. deploy user; ssh_authorized_keys writes /home/deploy/.ssh/authorized_keys.
  - name: deploy
    gecos: Strangle deploy
    groups: [sudo] # wheel on RHEL derivatives
    shell: /bin/bash
    sudo: ['ALL=(ALL) NOPASSWD:ALL']
    ssh_authorized_keys:
      - ssh-ed25519 AAAAC3Nza... strangle-deploy

write_files:
  # 1. host CA private key; the host signs its own host key with it.
  - path: /etc/ssh-ca/host_ca
    owner: root:root
    permissions: '0600'
    content: |
      -----BEGIN OPENSSH PRIVATE KEY-----
      <ssh-host-ca>
      -----END OPENSSH PRIVATE KEY-----
  # 3. user CA public key; sshd accepts user certificates signed with it.
  - path: /etc/ssh-ca/user_ca.pub
    owner: root:root
    permissions: '0644'
    content: |
      ssh-ed25519 AAAAC3Nza... strangle-user-ca

runcmd:
  # 1. use the host key the distribution generated; create one if the image lacks it.
  - test -f /etc/ssh/ssh_host_ed25519_key || ssh-keygen -q -t ed25519 -N '' -f /etc/ssh/ssh_host_ed25519_key
  # 1. sign it: certificate identity, principals = the names strangle dials, one year.
  - ssh-keygen -q -s /etc/ssh-ca/host_ca -I "host-$(hostname -s)" -n "$(hostname -s),$(hostname -f)" -V +52w /etc/ssh/ssh_host_ed25519_key.pub
  # 1 + 3. sshd drop-in: present the host certificate, trust the user CA.
  - |
    cat > /etc/ssh/sshd_config.d/99-strangle.conf <<'EOF'
    HostCertificate /etc/ssh/ssh_host_ed25519_key-cert.pub
    TrustedUserCAKeys /etc/ssh-ca/user_ca.pub
    EOF
  - systemctl restart ssh # sshd on RHEL derivatives
```

The matching strangle-side configuration:

```yaml
options:
  ssh:
    user: deploy
    host_key_policy: ca
    ca_files:
      - /run/secrets/ssh_host_ca.pub # host CA public key, authorized_keys format
    certificate:
      backend: internal
      ttl: 10m
      principals: [deploy]
      key_id_prefix: strangle
      internal:
        ca_key_file: /run/secrets/ssh_user_ca # user CA private key
```

Notes:

- The host certificate's principals must cover every name strangle dials the
  host by: short name, FQDN, and the IP address when the inventory uses
  addresses. A certificate is only valid for its own principals.
- Re-run the signing step after a host-key rotation or a rebuild from the
  image; the certificate does not travel with the key.
- The drop-in lives in `/etc/ssh/sshd_config.d/`, which both Debian/Ubuntu and
  RHEL include before their defaults, so it wins. `TrustedUserCAKeys` needs
  OpenSSH 7.6 or newer.
- With certificates in play the deploy key in `authorized_keys` is the
  first-access and non-certificate fallback; remove it if static public-key
  login should be impossible.

## Caveats

- `options.ssh` is frozen at worker start; changing it needs a master restart.
  Database-stored keys are the exception.
- `options.ssh.enabled` is accepted but ignored: the transport is always on.
  Inventory entries may set `ansible_connection=strangle_ssh`.
- Only `known_hosts` is file-based; trust decisions live in the database.
