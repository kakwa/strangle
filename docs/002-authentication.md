# 002. Authentication and access

Strangle has local accounts, browser sessions, global API tokens, and optional LDAP or OAuth2 logins. Every identity resolves to one of five roles — **admin**, **secret-manager**, **user**, **machine** and **viewer** — configured under `auth.roles` in `server.yml`.

## When authentication is on

Authentication is on unless `auth_disable: true` forces it off; with it set the server runs open, so use it only on trusted development setups. Without `auth_disable`, at least one login backend must be enabled — `auth.local.enabled`, `auth.ldap.enabled` or `auth.oauth2.enabled` — or the server refuses to start.

Local user login is switched on with `auth.local.enabled: true`; the LDAP and OAuth2 logins with `auth.ldap.enabled: true` and `auth.oauth2.enabled: true`, which then require the directory settings and client credentials respectively. An enabled local login with no accounts yet still starts the server; login attempts simply fail with 401 until `strangle-server user add` creates the first one.

When authentication is on, every `/api/v1` request needs a session or user token except `GET /health`, the `POST /login*` and `GET /login/oauth2*` endpoints, `POST /logout`, `GET /me` and the OpenAPI/Swagger endpoints. Project `hook` routes also accept `auth.token`.

## Local accounts

```sh
strangle-server user add <name> --password-stdin
strangle-server user list
strangle-server user remove <name>
```

Passwords are hashed with argon2id. The command reads the database DSN from `server.yml`; pass `-s` when it is not `config/server.yml`.

Local login is off by default and switched on with `auth.local.enabled: true`; accounts exist only in the database, so the flag and the accounts are independent.

## Browser sessions

```http
POST /api/v1/login
Content-Type: application/json

{"username": "alice", "password": "..."}
```

Login sets the `strangle_session` cookie (`HttpOnly`, `SameSite=Lax`, 12 hours). Sessions live in master memory, so a restart logs everyone out. The role is fixed for the lifetime of the session; a role reassignment takes effect at the next login. `POST /logout` destroys the session; `GET /me` reports the current identity and role.

## API tokens

Tokens are bearer credentials for their owner's account, valid against every project. They are managed through the API or the UI's token screen:

```http
POST   /api/v1/tokens
{"name": "ci", "ttl_hours": 72}

GET    /api/v1/tokens
DELETE /api/v1/tokens/ci
```

`GET` is open to every authenticated identity (each sees only their own tokens); `POST` and `DELETE` require the **admin** role. The raw value is returned once, in the create response; only its SHA-256 digest is stored. Send it as:

```http
Authorization: Bearer st_...
X-Strangle-Token: st_...
```

`ttl_hours` is optional; without it a token does not expire.

### Static hook token

`auth.token` is a machine credential accepted only by `POST /api/v1/projects/{project}/hook`. It is never a user identity. `auth.cli_token` is only a client-side setting for out-of-band API clients; the server ignores it.

## Roles

Roles are configured under `auth.roles`:

```yaml
auth:
  roles:
    default: viewer   # role for identities without a more specific mapping
    users:
      alice: admin
      bob: user
      vault-bot: secret-manager
      sync-bot: machine
    groups:
      ops: admin
      deployers: user
      secret-rotators: secret-manager
      tickers: machine
```

The roles, most to least privileged:

- `admin` manages projects, users and API tokens, on top of secret-manager.
- `secret-manager` manages secrets (create, update, rotate, delete) and SSH keys, on top of user.
- `user` triggers runs (playbook and host), accepts host keys, patches hosts and calls the project sync hook, on top of viewer.
- `machine` is a machine-to-machine identity: on top of viewer reads it may call the secret version ticker (`POST /projects/{project}/secret-tickers/{uuid}`) and the project sync hook (`POST /projects/{project}/hook`), and nothing else. Assign it to service accounts that report secret usage or trigger re-syncs from a CI system.
- `viewer` reads projects, hosts, runs and artifacts.

An identity's role is the **highest** of its default, its `users` entry and its groups' entries; a mapping never downgrades an identity. `machine` ranks just above `viewer` so that an explicit machine mapping survives the resolution against a viewer default. Roles apply to sessions (frozen at login, re-evaluated at the next login) and to bearer tokens (resolved from the token owner on every request; tokens carry no groups). When `auth.roles` is absent, every authenticated identity is admin, i.e. roles are not in effect.

Route gates: `user` or better is required to trigger runs and to patch/accept host keys; `secret-manager` or better is required to manage secrets and SSH keys; `admin` is required to manage API tokens; the sync hook admits `user` or better **or** `machine`. The ticker has no role gate — any authenticated identity may tick, including machine accounts. All read routes are open to every authenticated role. A rejected request gets `403` naming the required role(s).

## LDAP login

With `auth.ldap.enabled: true`, identities authenticate against a directory through `POST /api/v1/login/ldap` (username and password in the body, same shape as the local login). Enabling it makes `url` and `base_dn` required:

```yaml
auth:
  ldap:
    enabled: true
    url: ldap://ldap.example.com:389
    base_dn: dc=example,dc=com
    bind_dn: cn=admin,dc=example,dc=com   # service account, when anonymous reads are off
    bind_password: ...
    group_base_dn: ou=groups,dc=example,dc=com   # optional; enables group-role mapping
    ca_file: /etc/strangle/ldap-ca.pem    # optional; CA for an ldaps:// url
    skip_verify: false                    # optional; disable TLS verification
```

`POST /api/v1/login/ldap` authenticates the username/password pair: the server searches for the user under `base_dn` (filter `auth.ldap.user_filter`, default `(uid=%s)`), then verifies the password with a bind as the user's DN. Group membership comes from groups under `group_base_dn` whose `member` attribute contains the user DN, and feeds the `auth.roles.groups` mapping. A missing `group_base_dn` simply means no groups.

For an `ldaps://` url the connection is TLS. By default the system root CAs are trusted; set `ca_file` to a PEM bundle of the CA certificate(s) that signed the directory's certificate to trust a private or self-signed CA instead. `skip_verify: true` disables certificate verification entirely (for development only). `ca_file` is loaded and validated at startup, so a missing or unreadable file fails the server before it serves traffic.

## OAuth2 login

With `auth.oauth2.enabled: true`, the UI logs in through an OAuth2/OIDC provider (e.g. Keycloak) via the authorization-code flow. Enabling it makes the client credentials and the provider endpoints required:

```yaml
auth:
  oauth2:
    enabled: true
    client_id: strangle
    client_secret: ...
    auth_url: https://keycloak.example.com/realms/master/protocol/openid-connect/auth
    token_url: https://keycloak.example.com/realms/master/protocol/openid-connect/token
    user_info_url: https://keycloak.example.com/realms/master/protocol/openid-connect/userinfo
    redirect_url: https://strangle.example.com/api/v1/login/oauth2/callback
    groups_claim: groups   # optional userinfo claim
```

`GET /api/v1/login/oauth2` redirects the browser to the provider with a random one-use state; `GET /api/v1/login/oauth2/callback` exchanges the code, fetches the userinfo, resolves the identity from `username_claim` (default `preferred_username`, falling back to `sub`) and the groups from `groups_claim` (a JSON list or a comma-separated string), then sets the session cookie and returns to the UI. A failed exchange lands back at the UI with `?login_error=1`.
