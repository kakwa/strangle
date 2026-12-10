---
id: reference-secrets
title: 'Secrets reference'
---

# Secrets reference

Exhaustive reference for the secret store: endpoints, storage, masking and
rotation. For a goal-oriented walkthrough, see
[Manage secrets](./016-howto-secrets.md).

A playbook declares secret names; the worker resolves them at run time and
injects one `strangle_secrets` variable.

Values come from:

- **internal** secrets, stored in the database;
- **vault** secrets, which store only a KV path and read the value from
  Vault/OpenBao.

## Declaring and using secrets

```yaml
playbooks:
  - name: hypervisors
    playbook: hypervisor.yml
    secrets: [db_creds, api_token]
```

```jinja
{{ strangle_secrets.db_creds }}
{{ strangle_secrets.api_token }}
```

Names must match `[A-Za-z0-9._-]`. A value that parses as a JSON object or
array is passed structured; otherwise it is a raw string. A missing secret
fails the run before any task starts.

## Managing secrets

Per project, through the API or the _Secrets_ UI:

```text
GET    /api/v1/projects/{project}/secrets
POST   /api/v1/projects/{project}/secrets
GET    /api/v1/projects/{project}/secrets/{name}
PUT    /api/v1/projects/{project}/secrets/{name}
DELETE /api/v1/projects/{project}/secrets/{name}
POST   /api/v1/projects/{project}/secrets/{name}/rotate
```

The API never returns secret values: requests carry the values, responses only
the identity (name, type, vault path, version UUID, update time).

- **List** returns name, type, vault path and update time; never values.
- **Create** takes `name` and an internal `value`; the response never includes
  the value.
- **Get one** returns the identity and, for versioned secrets, the version
  UUID; never the value. Reads are logged.
- **Update** replaces an internal value or a vault path.
- **Delete** removes the secret and its history.
- **Rotate** creates a new version from the generator or an explicit `value`.

```sh
curl -X POST localhost:8080/api/v1/projects/site/secrets \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"name": "db_creds", "value": "{\"user\":\"app\",\"password\":\"s3cret\"}"}'
```

Names beginning with `__setting__`, `__metadata__` or `__old_values__` are
reserved.

## Storage and masking

Internal values are stored in the database, encrypted at rest (AES-GCM, always
on).

Secret values are replaced with `******` in task diffs, errors, facts and the
4 KiB failure tail before logging or storage. Structured values are masked
leaf by leaf. Previous values in `__old_values__` are masked too. A manual
secret keeps the last 10 previous values; a versioned secret keeps what its
rotation setting allows.

Only names cross the master/worker RPC boundary. The worker writes values to a
per-run `0600` extra-vars file and deletes it afterwards.

## Rotation

Give an internal secret a `setting` to generate and rotate it:

```json
{
  "type": "secret",
  "generator": { "kind": "random", "length": 32, "charset": "alnum" },
  "rotation": {
    "period": "30d",
    "coexisting": 2,
    "defer_if_active": true,
    "max_defer": "7d",
    "silence": "30d"
  }
}
```

Without a setting, the secret is manual and never rotates automatically.
Versioned secrets are rotated by a housekeeping pass that runs every hour; the
rotate endpoint works for both. `rotation.silence` is the quiet window after
which a versioned secret with no read or tick raises `secret.silent`; without
it, the secret is never reported silent.

Versioned secrets return a UUID. Clients can report usage without reading the
value:

```http
POST /api/v1/projects/{project}/secret-tickers/{uuid}
Content-Type: application/json

{"client": "svc-billing", "comment": "optional"}
```

`204` = current; `200` = a newer version exists; `410` = retired. The ticker is
optional. It has no role gate: any authenticated identity may tick, including
the machine role that exists for exactly these service accounts. The UUID must
belong to the named project.

See the [rotation design](./internals/005-secret-rotation.md) for companion
records and lifecycle details.
