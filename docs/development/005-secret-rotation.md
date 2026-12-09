---
id: dev-secret-rotation
title: 'Secret rotation'
slug: /development/secret-rotation
---

# 005. Secret rotation design

Versioned secrets use reserved companions named `__name__<KEY>`. They are system-managed: never listed or editable through the normal API. Deleting a secret deletes its companions.

## Companions

`__setting__<KEY>` controls generation and rotation:

| Field                      | Meaning                                                                                      |
| -------------------------- | -------------------------------------------------------------------------------------------- |
| `type`                     | `secret` or `login+password`.                                                                |
| `generator`                | Generator selection and parameters.                                                          |
| `rotation.period`          | Rotation interval; enables automatic rotation.                                               |
| `rotation.coexisting`      | Valid versions including current; default 1, minimum 1.                                      |
| `rotation.defer_if_active` | Default `true`; defer if evicting a version ticked in the last hour.                         |
| `rotation.max_defer`       | Default `7d`; rotate anyway after this. `0` means never force.                               |
| `rotation.silence`         | Quiet window after which the secret raises `secret.silent`; unset or `0` disables the check. |

Generators: `{ "kind": "random", "length": 32, "charset": "alnum" }`; kinds are `random`, `uuid`, `hex`, `base64`, `passphrase`. For `login+password`, use `generator.login` and `generator.password`; the value is `{"login": "...", "password": "..."}`.

`__metadata__<KEY>` holds `created`, `updated`, `last_read`, `next_rotation`, `deferred_since`, `current` and `versions[]`. Each version has `uuid`, `created`, `status` (`current`/`previous`), `last_used` and `clients` (identity → last tick). Clients unseen for 30 days are dropped.

`__old_values__<KEY>` is an ordered list of `{uuid, value}` for previous versions, newest first, at most `coexisting - 1`. Manual secrets keep at most 10 previous values for masking. Values are always encrypted at rest (see [Encryption at rest](../007-encryption-at-rest.md)).

## Reading and ticker

`GET /api/v1/projects/{project}/secrets/{name}` returns the identity plus `{"uuid": "..."}` for versioned secrets and updates `last_read`; the value is never returned.

```http
POST /api/v1/projects/{project}/secret-tickers/{uuid}
Content-Type: application/json

{"client": "svc-billing", "comment": "optional"}
```

| Response                                       | Meaning                                      |
| ---------------------------------------------- | -------------------------------------------- |
| `204`                                          | Current version; tick recorded.              |
| `200 {"status":"previous","current":"<uuid>"}` | Newer version exists; re-fetch.              |
| `410 {"current":"<uuid>"}`                     | Retired; re-fetch.                           |
| `404`                                          | Unknown project, or UUID not of this project |

The UUID is a handle, not a credential. Ticks are idempotent, debounced for 30 seconds per client/version, and never read the value.

## Rotation lifecycle

1. **Check:** defer and emit `rotation.deferred` if `defer_if_active` would evict a recently ticked version; after `max_defer`, proceed and emit `rotation.forced`.
2. **Generate:** create a value and UUID, unless the rotate endpoint supplied one.
3. **Shift:** move the old current value to `__old_values__`; evict beyond `coexisting - 1`. Evicted UUIDs return `410`.
4. **Apply:** push to a bound target system. No target is bound in the current build, so this is a no-op.
5. **Update metadata:** `current`, `updated`, `next_rotation`.

The automatic pass runs every hour and rotates the versioned secrets whose `rotation.period` is due; otherwise only the rotate endpoint triggers one. `rotation.silence` is per secret: when a versioned secret has had no read or tick for its window, the pass emits `secret.silent`. Silence never rotates.

## Events and invariants

Events are structured log entries: `secret.rotated`, `rotation.deferred`, `rotation.forced`, `version.stale` and `secret.silent`.

- Only `rotation.period` or an admin triggers rotation.
- `versions[]` and `__old_values__` describe the same previous versions.
- Deleting a secret deletes all companions.
- `__metadata__` is the source of truth; `secret_version_index` is only a UUID lookup.
