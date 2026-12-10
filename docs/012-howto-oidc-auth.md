---
id: howto-oidc-auth
title: 'Set up OIDC authentication'
---

# Set up OIDC authentication

This guide enables OAuth2/OIDC login for Strangle — any provider that speaks
the authorization-code flow with a userinfo endpoint (Keycloak, Authentik,
Authelia, GitLab, ...) — and maps provider groups to Strangle roles, so group
membership decides what each user may do. For every key of the `auth.oauth2`
block, see the [server.yml reference](./020-reference-server-yml.md#oauth2--oidc).

## 1. Enable the OAuth2 backend

```yaml
auth:
  oauth2:
    enabled: true
    client_id: strangle
    client_secret: <client-secret>
    auth_url: https://idp.example.com/realms/main/protocol/openid-connect/auth
    token_url: https://idp.example.com/realms/.../token
    user_info_url: https://idp.example.com/.../userinfo
    redirect_url: https://strangle.example.com/api/v1/login/oauth2/callback
```

`client_id`, `client_secret`, the three provider endpoints and `redirect_url`
become required when the backend is enabled. The example URLs are Keycloak's;
substitute your provider's equivalents.

`redirect_url` must point at this server's callback endpoint —
`https://<your-strangle-host>/api/v1/login/oauth2/callback`. Register exactly
that URI on the client (Keycloak: _Valid redirect URIs_).

## 2. Register a confidential client

In your provider, create an OAuth2/OIDC client for Strangle:

- **Flow:** authorization code (confidential client — Strangle exchanges the
  code with its `client_secret`).
- **Redirect URI:** the callback URL from step 1.
- **Scopes:** at least `openid`, `profile` and `email`; Strangle requests
  `openid profile email` by default (`scopes` overrides the list).

## 3. Map username and groups

Strangle reads the username from the userinfo response — `preferred_username`
by default, falling back to `sub`. Override with `username_claim` when your
provider uses another claim:

```yaml
auth:
  oauth2:
    # ...
    username_claim: email # example: use emails as usernames
```

Group-based role mapping needs a claim carrying the user's groups. It may hold
a JSON list or a single comma-separated string; leaving it empty disables group
resolution:

```yaml
auth:
  oauth2:
    # ...
    groups_claim: groups
```

For a private CA on the provider's TLS connection, point Strangle at it instead
of disabling verification:

```yaml
auth:
  oauth2:
    # ...
    ca_file: /etc/ssl/certs/idp-ca.pem
```

(`skip_tls_verify: true` exists but is development-only.)

## 4. Map groups to roles

Strangle roles, in increasing privilege: `viewer`, `machine`, `user`,
`secret-manager`, `admin` (see
[Roles](./020-reference-server-yml.md#roles)). Map the groups from the claim:

```yaml
auth:
  roles:
    default: viewer # identities matching no mapping get this role
    users:
      alice: admin # optional per-user override
    groups:
      strangle-admins: admin
      strangle-ops: secret-manager
      strangle-users: user
```

Resolution takes the **highest** of the default role, the role mapped for the
username and the roles mapped for each of the user's groups; a lower mapping
never downgrades. With `default: none`, identities that match no mapping are
denied access entirely. If you omit the whole `auth.roles` block, every
identity is an admin — set at least `default` before exposing Strangle beyond
localhost.

## 5. Restart and verify

Restart the server and open the UI — signing in redirects to
`/api/v1/login/oauth2`, which sends the browser to your provider; after
authentication the provider returns to the callback, Strangle sets the session
cookie and lands you back on the UI. A failed or expired flow (the login state
is only valid for 5 minutes) lands on `/?login_error=1` — start over.

The UI shows the projects, runs and hosts the identity's role allows; API
calls answer `403 insufficient-role` when the role is too low (see the
[API error model](./999-problems.md#insufficient-role)).

> [!TIP]
> Keep `auth.local.enabled: true` as a break-glass login while setting this
> up: local accounts created with `strangle-server user add` have no groups, so
> for them only `roles.default` and `roles.users` apply.
