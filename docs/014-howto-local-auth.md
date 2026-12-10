---
id: howto-local-auth
title: 'Set up local authentication'
---

# Set up local authentication

This guide enables local (password) login for Strangle and manages the
accounts. Local accounts are stored in the configured database and are
provisioned out of band with the `strangle-server user` command (not through
the API).

For the full `auth` configuration, see the
[server.yml reference](./022-reference-server-yml.md#authentication).

## 1. Enable local login

In `server.yml`:

```yaml
auth:
  local:
    enabled: true
```

> [!NOTE]
> Unless `auth_disable: true` is set (development only), Strangle refuses to
> start with no login backend enabled. Keep `auth.local.enabled: true` as a
> break-glass login when you also configure LDAP or OIDC.

## 2. Create an account

```sh
./bin/strangle-server user add <name> --password '<password>' -s server.yml
```

To avoid putting the password on the command line, read it from stdin:

```sh
./bin/strangle-server user add <name> --password-stdin -s server.yml
```

The command opens the database configured in `server.yml` (so run it against the
same `server.yml` the server uses). Passwords are stored as hashes.

## 3. Manage accounts

List accounts:

```sh
./bin/strangle-server user list -s server.yml
```

Remove an account:

```sh
./bin/strangle-server user remove <name> -s server.yml
```

## 4. Assign roles (optional)

Local accounts have no groups, so their role comes from `auth.roles.default`
and per-user mappings in `auth.roles.users`:

```yaml
auth:
  local:
    enabled: true
  roles:
    default: viewer
    users:
      admin: admin
      alice: user
```

Roles, in increasing privilege: `viewer`, `machine`, `user`, `secret-manager`,
`admin`. See [Roles](./022-reference-server-yml.md#roles).

## 5. Sign in

Restart the server (if it was running) and sign in with the account name and
password at `http://<host>:<port>/`. API clients can obtain a session the same
way via the login endpoint (see the [HTTP API reference](./028-reference-api.md)).
