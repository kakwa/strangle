---
id: howto-ldap-auth
title: 'Set up LDAP authentication'
---

# Set up LDAP authentication

This guide enables LDAP login for Strangle and maps directory groups to
Strangle roles, so group membership decides what each user may do. For every
key of the `auth.ldap` block, see the
[server.yml reference](./020-reference-server-yml.md#ldap).

## 1. Enable the LDAP backend

```yaml
auth:
  ldap:
    enabled: true
    url: ldaps://ldap.example.com
    base_dn: ou=people,dc=example,dc=com
```

`url` and `base_dn` become required when the backend is enabled. `base_dn` is
where user entries are searched; `url` accepts `ldap://` or `ldaps://`.

If your directory refuses anonymous reads, bind with a service account before
searching:

```yaml
auth:
  ldap:
    # ...
    bind_dn: cn=service,dc=example,dc=com
    bind_password: <password>
```

For an `ldaps://` URL with a private CA, point Strangle at it instead of
disabling verification:

```yaml
auth:
  ldap:
    # ...
    ca_file: /etc/ssl/certs/ldap-ca.pem
```

(`skip_tls_verify: true` exists but is development-only.)

## 2. Resolve groups

Group resolution is what makes role mapping possible. Set the base DN of the
group entries and the attribute that lists their members:

```yaml
auth:
  ldap:
    # ...
    group_base_dn: ou=groups,dc=example,dc=com
    group_user_attr: member # attribute on group entries listing member DNs
```

Leaving `group_base_dn` empty disables group (and group-role) resolution.
The search filter for user entries defaults to `(uid=%s)`; override it with
`user_filter` when your directory uses another attribute:

```yaml
auth:
  ldap:
    # ...
    user_filter: (sAMAccountName=%s) # example: Active Directory
```

## 3. Map groups to roles

Strangle roles, in increasing privilege: `viewer`, `machine`, `user`,
`secret-manager`, `admin` (see
[Roles](./020-reference-server-yml.md#roles)). Map the groups Strangle resolved
in the previous step:

```yaml
auth:
  roles:
    default: viewer # identities matching no mapping get this role
    groups:
      strangle-admins: admin
      strangle-ops: secret-manager
      strangle-users: user
```

Resolution takes the **highest** of the default role, the role mapped for the
username (`roles.users`) and the roles mapped for each of the user's groups;
a lower mapping never downgrades. With `default: none`, identities that match
no mapping are denied access entirely.

## 4. Restart and verify

Restart the server and sign in with an LDAP username and password. The UI
shows the projects, runs and hosts the identity's role allows; API calls
answer `403 insufficient-role` when the role is too low (see the
[API error model](./999-problems.md#insufficient-role)).

> [!TIP]
> Local accounts created with `strangle-server user add` have no groups, so
> for them only `roles.default` and `roles.users` apply.
