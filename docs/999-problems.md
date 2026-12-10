---
id: problems
title: 'API error model'
---

# 999. API error model

Every error the strangle API answers with is an [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) problem document, serialized as JSON with the media type `application/problem+json`. The document carries:

| Field      | Meaning                                                                                                                                                                             |
| ---------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `type`     | A URI reference identifying the condition. Strangle's type URLs point at the section of this page that describes the condition, so a client can de-reference any error it receives. |
| `title`    | A short, human-readable summary of the condition.                                                                                                                                   |
| `status`   | The HTTP status code of the response.                                                                                                                                               |
| `detail`   | A human-readable explanation specific to this occurrence.                                                                                                                           |
| `instance` | The URL of the request that triggered the error (set by the server).                                                                                                                |

`type` is stable and machine-readable; match on it. `detail` describes the occurrence and is free to change.

A failed request to `GET /api/v1/projects/acme` answers with:

```json
{
  "type": "https://github.com/kakwa/strangle/blob/main/docs/999-problems.md#unknown-project",
  "title": "Unknown project",
  "status": 404,
  "detail": "unknown project \"acme\"",
  "instance": "https://strangle.example.com/api/v1/projects/acme"
}
```

Every condition below shares this shape. Match on `type`, read `detail` for the occurrence, and use the hint to resolve it.

## 400 Bad Request

### invalid-request

A request that is malformed or fails validation: an unparsable body, a missing required field, or a value that no more specific condition covers.

**Hint:** check the body and required fields against the endpoint's schema in `/api/v1/openapi.json`; `detail` names the offending field.

### invalid-limit-or-cursor

The `limit` or `cursor` query parameter on a list endpoint is missing, not an integer, out of range, or not a cursor this server issued.

**Hint:** send `limit` as a positive integer within the server's maximum, and pass the cursor from the previous list response back unchanged — cursors are opaque and server-issued.

### invalid-run-id

The `{run}` path parameter is not a positive integer.

**Hint:** `{run}` must be the numeric run ID returned by the run endpoints; copy it from a list response instead of constructing it.

### invalid-json-patch

A JSON Patch body on the host-key decision endpoint is malformed, touches an unsupported path or operation, or carries a status other than `approved` or `rejected`.

**Hint:** send a JSON Patch array with supported operations on supported paths, and set the decision's `status` to `approved` or `rejected`.

### ssh-approval-disabled

A host key decision was requested while SSH is not configured, so there is no pending host key to decide.

**Hint:** SSH is not configured on this server; set it up (see [SSH](./013-howto-ssh.md)) before deciding host keys.

### invalid-secret-name

A secret name is missing or does not match the allowed character set (letters, digits, `.`, `_`, `-`).

**Hint:** rename the secret to use only letters, digits, `.`, `_` and `-`.

### reserved-secret-name

The secret name is reserved for the store's internals (the `__old_values__` companions of version-managed secrets) and cannot be used for a user secret.

**Hint:** `__old_values__` names belong to the store's version history; choose a different name.

### unknown-secret-type

A secret was requested with a type other than `internal` or `vault`.

**Hint:** set the secret's `type` to `internal` or `vault` (see [Secrets](./014-howto-secrets.md)).

### invalid-vault-secret

A vault-type secret request violates the rules of that type: storing a value, requesting version management, or a malformed KV path.

**Hint:** for `vault` secrets, do not send a value or request version management, and give a well-formed KV path (see [Vault secrets](./015-howto-vault-secrets.md)).

### vault-secret-externally-managed

An attempt to change the value of a vault-type secret. Its value lives in Vault and is managed there; only its path can be changed from strangle.

**Hint:** manage the value in Vault itself; from strangle only the secret's `path` can change.

### no-rotation-setting

A generation-based rotation was requested for a secret that has no rotation setting, so no generator can produce a new value.

**Hint:** give the secret a rotation setting first; generated rotation needs a generator configured (see [Secrets](./014-howto-secrets.md)).

### invalid-ssh-key

The supplied SSH private key material is not parseable.

**Hint:** `private_key` must contain a parseable SSH private key (OpenSSH or PEM format); check for truncation or stray headers.

## 401 Unauthorized

### not-authenticated

A request to an authenticated route carries no usable session or user token.

**Hint:** sign in (`POST /api/v1/login` or the OAuth2 flow) and retry with the session cookie or an `Authorization: Bearer <token>` header.

### invalid-credentials

A login attempt with an unknown user or a wrong password. Deliberately identical for both cases: the API must not allow account enumeration.

**Hint:** check the username and password. The error cannot distinguish an unknown user from a wrong password by design, so verify both rather than probing which one failed.

### authentication-disabled

A login attempt while authentication is turned off with `auth_disable`.

**Hint:** the server runs with `auth_disable: true`, so login endpoints are intentionally unavailable; remove that setting in `server.yml` (see [Server configuration](./020-reference-server-yml.md)) to log in.

### local-login-disabled

A local login attempt while the local backend is not enabled (`auth.local.enabled` is not `true`).

**Hint:** set `auth.local.enabled: true` in `server.yml` and create the first account with `strangle-server user add`, or log in through another backend.

### ldap-not-configured

A login attempt on the LDAP backend without a configured LDAP client.

**Hint:** configure the LDAP block (`auth.ldap.enabled`, `url`, `base_dn`) in `server.yml` (see [Server configuration](./020-reference-server-yml.md)).

### oauth2-not-configured

A login attempt on the OAuth2/OIDC backend without a configured client.

**Hint:** configure the OAuth2/OIDC block in `server.yml` (see [Server configuration](./020-reference-server-yml.md)).

## 403 Forbidden

### insufficient-role

The request's identity does not carry the role the route requires (for example, an admin-only action by a non-admin user).

**Hint:** `detail` names the required role; raise the identity's role through the `auth.roles` mappings (see [Roles](./020-reference-server-yml.md#roles)) or act with a more privileged identity.

## 404 Not Found

### unknown-project

The project named in the URL is not configured (or has no database row yet).

**Hint:** check the name against the projects in `project.yml` (see [Projects](./021-reference-project-yml.md)); names are matched exactly.

### unknown-playbook

The playbook named in the URL is not configured for its project.

**Hint:** check the playbook names configured for that project (see [Projects](./021-reference-project-yml.md)).

### unknown-secret

The secret named in the URL does not exist in its project. This also covers version-lookup and ticker failures that resolve to a missing secret (unknown version, unknown project name, owner mismatch, or a tick that references no secret).

**Hint:** check the secret name; for version lookups, use a version UUID the server previously issued for that secret.

### unknown-token

The personal access token named in the URL does not exist for its owner.

**Hint:** list the owner's tokens (`GET /api/v1/tokens`) and use a name that exists.

### unknown-run

The run named in the URL does not exist or does not belong to the project, playbook or host named in the URL.

**Hint:** the run ID must belong to that project, playbook and host; list runs first to get a valid ID.

### no-file-configured

A playbook file was requested for a kind the playbook has no configured path for, or for a configured path that is missing on disk.

**Hint:** check the playbook's file configuration: either no path is set for the requested kind, or the configured file is missing on disk.

### no-git-sync-configured

The project hook was called while the server has no git syncer configured, so no project can be synchronized.

**Hint:** configure git sync for the server before calling the project hook (see [Projects](./021-reference-project-yml.md)).

### no-pending-host-key

A host key decision was requested for a host that has no pending key awaiting a decision.

**Hint:** list pending keys (`GET /api/v1/projects/{project}/hostkeys`) and decide on a key that is actually pending.

### unknown-ssh-key

The SSH key named in the URL does not exist for its project.

**Hint:** check the key name against `GET /api/v1/projects/{project}/ssh-keys`.

## 409 Conflict

### conflict

The request would create a resource that already exists (a secret or SSH key with the same name) or a decision that contradicts the stored state (a host key fingerprint that does not match the pending key).

**Hint:** pick another name or update the existing resource instead; for host key decisions, the fingerprint in the patch must match the currently pending key.

## 413 Payload Too Large

### file-too-large

A playbook or inventory file exceeds the size limit the API serves.

**Hint:** reduce the playbook or inventory file below the size limit the API serves.

## 502 Bad Gateway

### bad-gateway

An upstream dependency failed: the git sync of the project hook.

**Hint:** the project's git sync failed upstream; check the git remote's reachability and credentials, and the server logs.

## 503 Service Unavailable

### token-storage-not-configured

A request to the personal access token endpoints while no token storage (database) is configured.

**Hint:** token endpoints need a database; configure `database.dsn` in `server.yml`.

### run-history-store-unavailable

A request to a run-history endpoint while no store is configured.

**Hint:** run history needs a store; configure `database.dsn` in `server.yml`.

### run-triggering-unavailable

A run trigger while no queue is configured, so runs cannot be started.

**Hint:** run triggering needs the job queue, which is PostgreSQL-only; use a `postgres://` DSN in `database.dsn`.

## 500 Internal Server Error

### internal

An unexpected error from the store, the queue or any other dependency. The raw error message is kept in `detail` to aid debugging; treat it as diagnostic, not as a stable contract.

**Hint:** `detail` carries the raw error for diagnosis; check the server logs (JSON on stderr) and report reproducible failures.
