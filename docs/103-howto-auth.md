---
id: howto-auth
title: 'Authentication overview'
---

# Authentication overview

Strangle authenticates API and UI requests against one or more login backends,
then authorizes the resulting identity with a role. Authentication establishes
who the user is; the role decides what they may do.

At least one backend must be enabled unless `auth_disable: true` is set
(development only). Local, LDAP and OAuth2/OIDC can be combined; keeping local
login enabled is a useful break-glass path.

## Login backends

| Backend                                 | Identity source             | Roles                                           |
| --------------------------------------- | --------------------------- | ----------------------------------------------- |
| [Local](./103-howto-local-auth.md)      | Accounts stored by Strangle | Roles stored on the account                     |
| [LDAP](./105-howto-ldap-auth.md)        | Directory entries           | Directory groups, mapped by `auth.roles.groups` |
| [OAuth2/OIDC](./104-howto-oidc-auth.md) | OIDC provider               | Groups claim, mapped by `auth.roles.groups`     |

Each backend has its own connection settings: directory URLs and filters for
LDAP, provider endpoints and claims for OAuth2/OIDC, and CLI-managed accounts
for local. See the setup guides above and the
[server.yml reference](./202-reference-server-yml.md#authentication).

## Roles

Roles, in increasing order of privilege:

| Role             | Grants                                                                                                             |
| ---------------- | ------------------------------------------------------------------------------------------------------------------ |
| `none`           | No access. Only valid as `auth.roles.default`, to deny identities that match no explicit mapping.                  |
| `viewer`         | Read projects, runs and hosts.                                                                                     |
| `machine`        | Viewer reads plus the secret version ticker and the project sync hook; it cannot trigger runs or manage resources. |
| `user`           | Trigger runs, accept host keys and manage run artifacts, on top of `viewer`.                                       |
| `secret-manager` | Manage secrets and SSH keys, on top of `user`. API tokens, projects and users stay `admin` territory.              |
| `admin`          | Manage projects, users and API tokens, on top of `secret-manager`.                                                 |

## Role resolution

An identity gets the highest of:

- `auth.roles.default` — the fallback for identities with no more specific
  role; it defaults to `viewer`.
- the roles mapped for each of its groups in `auth.roles.groups`.
- for a local account, the roles stored on the account itself.

A lower mapping never downgrades a higher one. Local account roles are set with
`--role` on `strangle-server user add` or `user update`, and a role change
applies at the account's next login.

If the `auth.roles` block is absent entirely, every authenticated identity is
an `admin`. Set it explicitly to restrict access.

## Configuration

A typical configuration keeps local login as a fallback and maps directory
groups to roles:

```yaml
auth:
  local:
    enabled: true
  roles:
    default: viewer
    groups:
      strangle-admins: admin
      strangle-ops: secret-manager
      strangle-users: user
```

The group mapping is shared by LDAP and OAuth2/OIDC; local accounts ignore it
and use their stored roles instead.

## Next steps

- [Set up local authentication](./103-howto-local-auth.md)
- [Set up OIDC authentication](./104-howto-oidc-auth.md)
- [Set up LDAP authentication](./105-howto-ldap-auth.md)
- [server.yml reference](./202-reference-server-yml.md#authentication)
