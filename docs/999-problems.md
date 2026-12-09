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

## 400 Bad Request

### invalid-request

A request that is malformed or fails validation: an unparsable body, a missing required field, or a value that no more specific condition covers.

### invalid-limit-or-cursor

The `limit` or `cursor` query parameter on a list endpoint is missing, not an integer, out of range, or not a cursor this server issued.

### invalid-run-id

The `{run}` path parameter is not a positive integer.

### invalid-json-patch

A JSON Patch body on the host-key decision endpoint is malformed, touches an unsupported path or operation, or carries a status other than `approved` or `rejected`.

### ssh-approval-disabled

A host key decision was requested while SSH is not configured, so there is no pending host key to decide.

### invalid-secret-name

A secret name is missing or does not match the allowed character set (letters, digits, `.`, `_`, `-`).

### reserved-secret-name

The secret name is reserved for the store's internals (the `__old_values__` companions of version-managed secrets) and cannot be used for a user secret.

### unknown-secret-type

A secret was requested with a type other than `internal` or `vault`.

### invalid-vault-secret

A vault-type secret request violates the rules of that type: storing a value, requesting version management, or a malformed KV path.

### vault-secret-externally-managed

An attempt to change the value of a vault-type secret. Its value lives in Vault and is managed there; only its path can be changed from strangle.

### no-rotation-setting

A generation-based rotation was requested for a secret that has no rotation setting, so no generator can produce a new value.

### invalid-ssh-key

The supplied SSH private key material is not parseable.

## 401 Unauthorized

### not-authenticated

A request to an authenticated route carries no usable session or user token.

### invalid-credentials

A login attempt with an unknown user or a wrong password. Deliberately identical for both cases: the API must not allow account enumeration.

### authentication-disabled

A login attempt while authentication is turned off with `auth_disable`.

### local-login-disabled

A local login attempt while the local backend is not enabled (`auth.local.enabled` is not `true`).

### ldap-not-configured

A login attempt on the LDAP backend without a configured LDAP client.

### oauth2-not-configured

A login attempt on the OAuth2/OIDC backend without a configured client.

## 403 Forbidden

### insufficient-role

The request's identity does not carry the role the route requires (for example, an admin-only action by a non-admin user).

## 404 Not Found

### unknown-project

The project named in the URL is not configured (or has no database row yet).

### unknown-playbook

The playbook named in the URL is not configured for its project.

### unknown-secret

The secret named in the URL does not exist in its project. This also covers version-lookup and ticker failures that resolve to a missing secret (unknown version, unknown project name, owner mismatch, or a tick that references no secret).

### unknown-token

The personal access token named in the URL does not exist for its owner.

### unknown-run

The run named in the URL does not exist or does not belong to the project, playbook or host named in the URL.

### no-file-configured

A playbook file was requested for a kind the playbook has no configured path for, or for a configured path that is missing on disk.

### no-git-sync-configured

The project hook was called while the server has no git syncer configured, so no project can be synchronized.

### no-pending-host-key

A host key decision was requested for a host that has no pending key awaiting a decision.

### unknown-ssh-key

The SSH key named in the URL does not exist for its project.

## 409 Conflict

### conflict

The request would create a resource that already exists (a secret or SSH key with the same name) or a decision that contradicts the stored state (a host key fingerprint that does not match the pending key).

## 413 Payload Too Large

### file-too-large

A playbook or inventory file exceeds the size limit the API serves.

## 502 Bad Gateway

### bad-gateway

An upstream dependency failed: the git sync of the project hook.

## 503 Service Unavailable

### token-storage-not-configured

A request to the personal access token endpoints while no token storage (database) is configured.

### run-history-store-unavailable

A request to a run-history endpoint while no store is configured.

### run-triggering-unavailable

A run trigger while no queue is configured, so runs cannot be started.

## 500 Internal Server Error

### internal

An unexpected error from the store, the queue or any other dependency. The raw error message is kept in `detail` to aid debugging; treat it as diagnostic, not as a stable contract.
