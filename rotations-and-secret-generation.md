# Rotations & Secret generation

Companions are stored with the secret under reserved names `__name__<KEY>`.
They are system-managed: never listed, exported, or manageable through the normal secret API.

## `__setting__<KEY>`

JSON object controlling generation and rotation.

| Field | Description |
|---|---|
| `type` | `secret` or `login+password` |
| `generator` | generator selection and parameters |
| `rotation.period` | duration between rotations (e.g. `30d`); when set, the secret rotates automatically |
| `rotation.coexisting` | values kept valid at a given time: current plus `coexisting - 1` previous ones (bounds `__old_values__`). Default `1`, minimum `1` |
| `rotation.defer_if_active` | default `true`. Postpone rotation (and alert) if it would evict a version ticked within the last hour |
| `rotation.max_defer` | default `7d`. After this long deferred, rotate anyway and alert. `0` = never force |

Without a setting companion a secret stays manually managed, never rotated.

`generator` example: `{ "kind": "random", "length": 32, "charset": "alnum" }`
(`kind`: `random`, `uuid`, `hex`, `base64`, `passphrase`).
For `login+password`, use `generator.login` and `generator.password`; the stored value is `{ "login": "...", "password": "..." }`.

## `__metadata__<KEY>`

JSON object.

| Field | Description |
|---|---|
| `created` | when the secret was first stored |
| `updated` | when the current value was last set |
| `last_read` | last time the current value was read (server-side) |
| `next_rotation` | scheduled next rotation, if any |
| `current` | UUID of the current version |
| `versions[]` | one entry per valid version, newest first |

Each `versions[]` entry:

| Field | Description |
|---|---|
| `uuid` | random v4, opaque, never derived from the value |
| `created` | when this value was set |
| `status` | `current` or `previous` |
| `last_used` | latest tick across clients (max of `clients[*]`) |
| `clients` | map of client identity to last tick time |

Clients not seen for 30 days are dropped from `clients`.

## `__old_values__<KEY>`

Encrypted like the secret itself. Ordered list, newest first, of `{ uuid, value }` for previous versions only. Length is always `<= coexisting - 1`.

## Reading

```
GET /api/v1/projects/{project}/secrets/{name}
-> { "value": "...", "uuid": "..." }
```

Updates `last_read`. Clients that want to report usage keep the `uuid` next to the cached value.

## Watchdog: `ticker/<uuid>`

```
POST /api/v1/ticker/{uuid}
{ "client": "svc-billing", "comment": "optional" }
```

| Response | Meaning |
|---|---|
| `204` | version is current, tick recorded |
| `200 { "status": "previous", "current": "<uuid>" }` | tick recorded, newer version exists: re-fetch |
| `410 { "current": "<uuid>" }` | version retired: re-fetch |
| `404` | unknown UUID |

Rules:

- The UUID is a handle, not a credential; the endpoint still requires client authentication.
- Ticks are idempotent, debounced (ignore within 30s per client and version) and rate limited.
- The ticker never touches the secret value.
- Ticking is optional; without it only `last_read` is available.

## Rotation lifecycle

Triggered by `rotation.period` or an admin action.

1. **Check:** if `defer_if_active` and the evicted version was recently ticked, postpone and emit `rotation.deferred`. After `max_defer`, proceed and emit `rotation.forced`.
2. **Generate:** new value, new UUID.
3. **Shift:** old current moves to `__old_values__`; evict the oldest beyond `coexisting - 1` (it returns `410` on its next tick).
4. **Apply:** if bound to a target system, push the new credential before marking it current; on failure abort and keep the old state.
5. **Update metadata:** `current`, `updated`, `next_rotation`.

## Events

`secret.rotated`, `rotation.deferred`, `rotation.forced`, `version.stale` (previous version still ticked past its migration window), `secret.silent` (no tick or read for too long; alert only).

## Invariants

- Silence never triggers rotation; only `period` or an admin does.
- `versions[]` and `__old_values__` describe the same set of previous versions.
- Deleting the secret deletes all its companions.
