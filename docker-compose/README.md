# Local integration stack

`docker-compose.yml` brings up everything strangle integrates against, on
fixed host localhost ports so the integration tests can reach it from the
host:

| Service     | Image                             | Host port(s) | Purpose                                           |
| ----------- | --------------------------------- | ------------ | ------------------------------------------------- |
| `vault`     | `hashicorp/vault:1.17` (dev mode) | 8200         | KV v2 vault-type secrets + SSH certificate engine |
| `postgres`  | `postgres:16`                     | 5432         | strangle's database                               |
| `ldap`      | `osixia/openldap:1.5.0`           | 389, 636     | LDAP-backed authentication                        |
| `keycloak`  | `quay.io/keycloak/keycloak:25.0.6` (start-dev) | 10443 | OAuth2/OIDC-backed authentication |
| `node-1`    | `strangle-test-ssh-node:local`    | 2201         | Simulated SSH target node (user `abc`)            |
| `node-2`    | `strangle-test-ssh-node:local`    | 2202         | Simulated SSH target node (user `abc`)            |
| `node-3`    | `strangle-test-ssh-node:local`    | 2203         | Simulated SSH target node (user `abc`)            |
| `node-4`    | `strangle-test-ssh-node:local`    | 2204         | Simulated SSH target node (user `abc`)            |

The node image is built from `linuxserver/openssh-server` through
[`Dockerfile.node`](Dockerfile.node), which adds `python3` — Ansible modules
require a Python interpreter on the remote hosts.

## Usage

```sh
make start-deps   # bring the stack up, wait for health, print the Vault AppRole credentials
make stop-deps    # tear it down (named volumes are kept)
```

Both targets use the container runtime detected by the Makefile: podman is
preferred (its user docker-API socket must be active, e.g.
`systemctl --user enable --now podman.socket`), the docker daemon is the
fallback. Override with `make CONTAINER=docker start-deps`.

Everything is dev-mode with throwaway credentials:

- **Vault**: dev server, root token `root` (`VAULT_TOKEN=root`), in-memory
  state — it is wiped on every start. `docker-compose/vault/init.sh` configures the
  rest deterministically: the KV v2 mount at `secret/`, the SSH secrets
  engine with a CA and the `strangle` signing role, and the `strangle`
  AppRole (policy: `secret/data/projects/*` create/read/update and
  `ssh/sign/*`). The write capabilities are for the integration tests,
  which seed KV entries themselves; strangle itself only reads.
  `make start-deps` prints the AppRole `role_id`/`secret_id`; the secret ID
  is a fresh one each time.
- **PostgreSQL**: user `postgres`, trust auth, no password. Not needed by the
  dedicated test stack under `tests/` (it uses SQLite). If a host PostgreSQL
  already binds 5432, this service cannot start: `make test`/`make coverage`
  reuse the host server for the integration tests, while `make start-deps`
  needs the port free.
- **LDAP**: base DN `dc=example,dc=com`, admin `cn=admin,dc=example,dc=com`
  / `admin`, and a service user `uid=strangle,ou=people,dc=example,dc=com` /
  `strangle` (seeded from `ldap/ldif/50-bootstrap.ldif`). Anonymous reads
  are not allowed by the image's ACLs — bind as admin or the service user.
- **Keycloak**: admin `admin` / `admin` (console on `http://127.0.0.1:10443`).
  A pre-provisioned `strangle` realm is imported on start
  (`keycloak/realm-strangle.json`) with an OIDC client and a test user:
  client `strangle` / secret `strangle-secret`, user `alice` / `alice`
  (`alice@example.com`). The redirect URI allows
  `http://127.0.0.1:8080/api/v1/login/oauth2/callback` (and localhost).
- **Nodes**: user `abc`, passwords `node-1-password` / `node-2-password` /
  `node-3-password` / `node-4-password` (sshd listens on 2222 inside the
  container, mapped to 2201/2202/2203/2204 on the host). `USER_NAME: abc` keeps
  the image's built-in `abc` user (the entrypoint would otherwise rename it to
  `linuxserver.io`); `PUID`/`PGID: 1001` set its uid/gid. The shared public key
  is mounted read-only at `/keys/authorized_keys` and copied to
  `/config/.ssh/authorized_keys` by the entrypoint via `PUBLIC_KEY_FILE`.

## Keycloak (OAuth2/OIDC) login for strangle

The stack ships a ready-to-use Keycloak realm (`strangle`) so you can log in to
strangle via OAuth2/OIDC without manual Keycloak setup.

1. Start the stack (`make start-deps`) and the server using the test config
   (`./bin/strangle-server serve -s tests/server.yml -c tests/project.yml`).
2. In `tests/server.yml`, comment out `auth_disable: true` and uncomment the
   `auth.oauth2` block (the endpoints/credentials match the imported realm).
   Restart the server.
3. Open <http://127.0.0.1:8080> and sign in via Keycloak with `alice` / `alice`.

Notes: the OAuth2 client is confidential (`strangle` / `strangle-secret`) and
its redirect URI is `http://127.0.0.1:8080/api/v1/login/oauth2/callback`. The
realm is re-imported only on a fresh Keycloak start; to re-provision it, remove
the stack volumes (`make stop-deps` then remove the `docker-compose` volumes)
and start again.

## SSH key for strangle

A shared Ed25519 keypair lives in [`ssh/`](ssh/README.md): the public key is
bind-mounted read-only at `/keys/authorized_keys` on all four nodes (the image
entrypoint copies it to the user's `authorized_keys`), so strangle can dial
every node with the key instead of the per-node passwords (passwords are
per-node, but a playbook's static `options.ssh.password` is a single value, so
key auth is the practical choice for multi-host playbooks). The private key is
loaded into the `ssh_keys` table — one row per project — by the loader tool
[`tests/stackload`](../tests/stackload/main.go), which is idempotent.

## Running the integration tests

The integration suites (`tests/integration/...`, plus the live-Vault tests in
`utils/vault`) need a live PostgreSQL and Vault. `make test` and
`make coverage` set this up automatically through
[`scripts/run-with-deps.sh`](../scripts/run-with-deps.sh):

- If `STRANGLE_TEST_DSN` and `STRANGLE_TEST_VAULT_ADDR` are already set (for
  example by CI services), the suites run against them and nothing is
  started.
- Otherwise a PostgreSQL reachable with trust auth as `postgres` on
  `127.0.0.1:5432` (a system server, or this stack's if already up) is
  reused, and the stack's dev Vault is started with the detected container
  runtime. The AppRole credentials are derived from the root token. Services
  started by the run are torn down again; pre-existing ones are left up.
- Without the environment and without a container runtime, the suites skip.

A manual setup still works for targeting the full stack (LDAP, Keycloak,
nodes):

```sh
make start-deps
export STRANGLE_TEST_DSN='postgres://postgres@127.0.0.1:5432/postgres'
export STRANGLE_TEST_VAULT_ADDR='http://127.0.0.1:8200'
export STRANGLE_TEST_VAULT_ROLE_ID='<printed by make start-deps>'
export STRANGLE_TEST_VAULT_SECRET_ID='<printed by make start-deps>'

make test
```

The `STRANGLE_TEST_VAULT_*` variables are not needed by any other test, and
without them the Vault tests skip.

## Port conflicts

The stack pins standard ports on localhost. If one is taken (for example a
system PostgreSQL on 5432), run a copy of the compose file with the mapping
changed — compose merges *append* port lists, so a second `-f` file cannot
remove the base mapping:

```sh
sed 's|"5432:5432"|"127.0.0.1:5433:5432"|' docker-compose/docker-compose.yml > /tmp/strangle-deps.yml
docker compose -f /tmp/strangle-deps.yml -p strangle-deps up -d --wait
```

and point `STRANGLE_TEST_DSN` at `127.0.0.1:5433`.

## State

Named volumes `postgres-data`, `ldap-data` and `ldap-config` survive
`make stop-deps` (and re-runs of `start-deps`). Vault is in-memory and
re-seeded on every start. To reset everything, including the volumes:

```sh
make stop-deps
podman volume rm docker-compose_postgres-data docker-compose_ldap-data docker-compose_ldap-config
# (docker volume rm ... if the stack ran under docker)
```

(`make start-deps` runs compose without `-p`, so the project — and therefore
the volume names — is `docker-compose`. An explicit `-p <name>` changes them to
`<name>_postgres-data` and so on.)
