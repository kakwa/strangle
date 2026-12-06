# 006. Vault secrets

Vault-type secrets store only a KV v2 path in strangle. Values stay in Vault/OpenBao and are read on demand; strangle never writes to the store. This is separate from the Vault backend used to sign [SSH certificates](004-ssh.md#vault).

## Configure the server

```yaml
vault:
  addr: https://vault.example.com   # required; absent means unconfigured
  namespace: ""                     # optional
  kv: secret                        # KV v2 mount, default "secret"
  auth_mount: approle               # AppRole mount, default "approle"
  role_id_file: /run/secrets/vault_role_id     # or role_id inline
  secret_id_file: /run/secrets/vault_secret_id # or secret_id inline
  ca_cert_file: /etc/ssl/vault-ca.pem          # optional
```

The block is active when `addr` is set. Without it, vault secrets can be created and listed but reading returns `503`.

Strangle logs in through AppRole and caches the token until shortly before lease expiry. The role needs read access to the used paths:

```hcl
path "secret/data/projects/*" {
  capabilities = ["read"]
}
```

## Store a value

Strangle reads the value under the secret's own key. For secret `db_creds` at path `projects/site/db`:

```sh
vault kv put secret/projects/site/db db_creds='{"user":"app","password":"s3cret"}'
```

The path is relative to the KV mount and rejects empty, `.` or `..` segments.

## Manage vault-type secrets

Use the normal secret endpoints with `type: vault` and `path`:

```http
POST /api/v1/projects/site/secrets
Content-Type: application/json

{"name": "db_creds", "type": "vault", "path": "projects/site/db"}
```

- Create stores only name, type and path.
- Update changes the path; a vault secret accepts no `value`.
- List never returns the value.
- Detail and export resolve values on demand.

| Condition                | Response |
| ------------------------ | -------- |
| Missing KV secret or key | `404`    |
| Vault not configured     | `503`    |
| Other Vault error        | `502`    |

The worker resolves values at run time and injects them as `strangle_secrets.<name>`. See [Secrets](005-secrets.md).

For local development, [`docker-compose/`](../docker-compose/README.md) provides a dev Vault with a KV v2 mount, SSH engine and seeded `strangle` AppRole. `make start-deps` prints the credentials.
