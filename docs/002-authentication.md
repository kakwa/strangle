# 002. Authentication and access

Strangle has local accounts, browser sessions and project-scoped API tokens. OAuth2 and LDAP are **not implemented yet**.

## When authentication is on

Authentication is enabled as soon as one local account exists. With no accounts, the server is open. `auth_disable: true` forces it off even when accounts exist; use only on trusted development setups.

When authentication is on, every `/api/v1` request needs a session or user token except `GET /health`, `POST /login`, `POST /logout`, `GET /me` and the OpenAPI/Swagger endpoints. Project `hook` routes also accept `auth.token`.

## Local accounts

```sh
strangle-cli user add <name> --password-stdin
strangle-cli user list
strangle-cli user remove <name>
```

Passwords are hashed with argon2id. The CLI reads the database DSN from `server.yml`; pass `-s` when it is not `config/server.yml`.

## Browser sessions

```http
POST /api/v1/login
Content-Type: application/json

{"username": "alice", "password": "..."}
```

Login sets the `strangle_session` cookie (`HttpOnly`, `SameSite=Lax`, 12 hours). Sessions live in master memory, so a restart logs everyone out. `POST /logout` destroys the session; `GET /me` reports the current identity.

## API tokens

Tokens are bearer credentials scoped to one project.

```sh
strangle-cli token create ci --user admin --project edge --ttl 72h
strangle-cli token list [--user admin] [--project edge]
strangle-cli token remove ci --user admin --project edge
```

The raw value is printed once; only its SHA-256 digest is stored. Send it as:

```http
Authorization: Bearer st_...
X-Strangle-Token: st_...
```

`--ttl` is optional; without it a token does not expire.

### Static hook token

`auth.token` is a machine credential accepted only by `POST /api/v1/projects/{project}/hook`. It is never a user identity. `auth.cli_token` is only the token the CLI reads from `server.yml`.

## Project access

```sh
strangle-cli project grant alice edge
strangle-cli project revoke alice edge
strangle-cli project list [--user alice]
```

While no membership exists, every authenticated user sees every project. After the first membership is created, users see only their projects. Project tokens are always restricted to their own project.

The `groups` and `group_users` tables currently grant no roles or access.

## Planned: OAuth2 and LDAP

OAuth2/OIDC and LDAP login are future work. The `docker-compose/` Keycloak and OpenLDAP containers are placeholders. Planned work also includes mapping users/groups to Admin, User and Viewer roles; today only project membership and token scope control access.
