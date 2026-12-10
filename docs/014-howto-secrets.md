---
id: howto-secrets
title: 'Manage secrets'
---

# Manage secrets

Strangle keeps encrypted values in the database and injects them into playbook
runs as variables, so playbooks never carry credentials in their files. This
guide covers the two ways to provide secret values — internal storage and
Vault/OpenBao — and how playbooks consume them. For the key-by-key reference,
see [Secrets](./024-reference-secrets.md).

## 1. Store a secret

Internal storage encrypts values at rest with the server's
`encryption.key` (see [Set up key server
parameters](./010-howto-server-setup.md)). Create a secret in the UI under
**Secrets**, or through the API:

```text
POST /api/v1/projects/{project}/secrets
```

Keys added per project are listed with
`GET /api/v1/projects/{project}/secrets`; values are never returned after
creation.

## 2. Or read from Vault/OpenBao

A secret can instead point at a KV v2 path; the value is resolved from the
Vault at run time and never stored by Strangle:

```yaml
# in the secret's definition, type: vault
vault:
  mount: secret
  path: projects/site/db_password
```

For this to work the server needs a `vault` block in `server.yml`:

```yaml
vault:
  addr: https://vault.example.com
  kv: secret                        # KV v2 mount (default "secret")
  auth_mount: approle               # AppRole mount (default "approle")
  role_id_file: /run/secrets/vault_role_id
  secret_id_file: /run/secrets/vault_secret_id
```

The AppRole needs read access to the used KV paths, e.g.
`path "secret/data/projects/*" { capabilities = ["read"] }`. Without the
server block, vault-type secrets can be created and listed but resolving them
fails. Full details are in [Vault-backed secrets](./015-howto-vault-secrets.md).

## 3. Consume the secret in a playbook

A playbook declares the secret names it uses; the worker resolves them at run
time and injects one `strangle_secrets` variable:

```yaml
# strangle.yml
playbooks:
  - name: demo
    playbook: site.yml
    secrets: [db_creds]
```

```jinja
{{ strangle_secrets.db_creds }}
```

A missing secret fails the run before any task starts. Names beginning with
`__setting__`, `__metadata__` or `__old_values__` are reserved.

Only secrets attached to the run's project are present; values are injected in
memory for the run and are not written to disk.

## Where to go next

- [Vault-backed secrets](./015-howto-vault-secrets.md) — the full Vault integration.
- [Secrets reference](./024-reference-secrets.md) — every key and field.