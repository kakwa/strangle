---
id: howto-ssh-host-keys
title: 'Set up SSH host keys'
---

# Set up SSH host keys

Every playbook uses `strangle_ssh`, the built-in Go SSH transport; no `ssh`,
`sftp` or `rsync` binary is spawned. Connections are lazy and pooled per
playbook scope, so they are reused across tasks and runs. Host-key trust is
the first of three SSH guides:

1. [Host keys](./106-howto-ssh-host-keys.md) — how strangle decides a host is
   trustworthy: pre-signed host certificates, manual approval in the UI, and
   the acceptance policies.
2. [Static deploy keys](./107-howto-ssh-static-deploy-keys.md) — the keys
   strangle authenticates with.
3. [Short-lived certificates](./108-howto-ssh-short-lived-certificates.md) —
   short-lived user certificates issued on dial instead of a static key.

`options.ssh` is frozen at worker start; changing it needs a master restart
(database-stored keys are the exception). `options.ssh.enabled` is accepted
but ignored: the transport is always on. Inventory entries may set
`ansible_connection=strangle_ssh`. The full option set is in the
[SSH options reference](./205-reference-ssh.md).

Before connecting, strangle verifies the host's key. How strictly it does so
depends on how host keys are provisioned — pre-signed certificates or manual
approval of pending keys — and on the acceptance policy for the remaining
cases.

## Pre-signed host keys

With the `ca` policy, strangle trusts any host presenting a certificate signed
by one of the `ca_files` CAs — no per-host approval, scales to a fleet:

```yaml
options:
  ssh:
    user: deploy
    host_key_policy: ca
    ca_files:
      - /run/secrets/ssh_host_ca.pub # host CA public key, authorized_keys format
```

Generate the host CA once, out of band; the private key stays with the hosts,
the public key goes into strangle's `ca_files`:

```sh
# host CA: private key -> hosts, public key -> strangle ca_files
ssh-keygen -t ed25519 -N '' -C strangle-host-ca -f ssh-host-ca
```

New hosts can sign their own host keys on first boot with cloud-init:

```yaml
#cloud-config
# Inject the key material through your own channel (NoCloud seed, cloud-init
# secrets, image baking); never commit it to a repository.

write_files:
  # Host CA private key; the host signs its own host key with it.
  - path: /etc/ssh-ca/host_ca
    owner: root:root
    permissions: '0600'
    content: |
      -----BEGIN OPENSSH PRIVATE KEY-----
      <ssh-host-ca>
      -----END OPENSSH PRIVATE KEY-----

runcmd:
  # Use the host key the distribution generated; create one if the image lacks it.
  - test -f /etc/ssh/ssh_host_ed25519_key || ssh-keygen -q -t ed25519 -N '' -f /etc/ssh/ssh_host_ed25519_key
  # Sign it: certificate identity, principals = the names strangle dials, one year.
  - ssh-keygen -q -s /etc/ssh-ca/host_ca -I "host-$(hostname -s)" -n "$(hostname -s),$(hostname -f)" -V +52w /etc/ssh/ssh_host_ed25519_key.pub
  # sshd drop-in: present the host certificate.
  - |
    cat > /etc/ssh/sshd_config.d/99-strangle.conf <<'EOF'
    HostCertificate /etc/ssh/ssh_host_ed25519_key-cert.pub
    EOF
  - systemctl restart ssh # sshd on RHEL derivatives
```

Notes:

- The host certificate's principals must cover every name strangle dials the
  host by: short name, FQDN, and the IP address when the inventory uses
  addresses. A certificate is only valid for its own principals.
- Re-run the signing step after a host-key rotation or a rebuild from the
  image; the certificate does not travel with the key.
- The drop-in lives in `/etc/ssh/sshd_config.d/`, which both Debian/Ubuntu and
  RHEL include before their defaults, so it wins.

## Manual approval in the UI

With the default `api` policy, unknown keys become pending and block the
connection until approved. Approve or reject them in the UI, or through the
API:

```text
GET   /api/v1/projects/{project}/hostkeys
PATCH /api/v1/projects/{project}/hosts/{host}
```

The PATCH body is JSON Patch; set `status` to `approved` or `rejected`. An
optional `fingerprint` must match the pending key. Changed keys are rejected.

## Acceptance policies

The `host_key_policy` option decides what happens when a host's key is
unknown or changes:

| Policy          | Behavior                                                                         |
| --------------- | -------------------------------------------------------------------------------- |
| `api` (default) | Unknown keys become pending and block the connection; changed keys are rejected. |
| `known_hosts`   | Strict check against `known_hosts_file`.                                         |
| `ca`            | Trust host certificates signed by `ca_files`.                                    |
| `auto`          | Trust the first key, reject later changes.                                       |
| `insecure`      | Accept anything; development only.                                               |

Trust decisions live in the database, per project, and are shared by all its
playbooks. Only `known_hosts_file` is file-based.
