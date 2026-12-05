# Local integration stack

`docker-compose.yml` brings up everything strangle integrates against, on
fixed host localhost ports so the integration tests can reach it from the
host:

| Service     | Image                             | Host port(s) | Purpose                                           |
| ----------- | --------------------------------- | ------------ | ------------------------------------------------- |
| `vault`     | `hashicorp/vault:1.17` (dev mode) | 8200         | KV v2 vault-type secrets + SSH certificate engine |
| `postgres`  | `postgres:16`                     | 5432         | strangle's database                               |
| `ldap`      | `osixia/openldap:1.5.0`           | 389, 636     | LDAP-backed authentication                        |
| `keycloak`  | `keycloak:25.0.6` (start-dev)     | 8080         | OAuth2/OIDC-backed authentication                 |
| `node-1`    | `linuxserver/openssh-server`      | 2201         | Simulated SSH target node (user `abc`)            |
| `node-2`    | `linuxserver/openssh-server`      | 2202         | Simulated SSH target node (user `abc`)            |
| `node-3`    | `linuxserver/openssh-server`      | 2203         | Simulated SSH target node (user `abc`)            |
| `node-4`    | `linuxserver/openssh-server`      | 2204         | Simulated SSH target node (user `abc`)            |

## Usage

```sh
make start-deps   # bring the stack up, wait for health, print the Vault AppRole credentials
make stop-deps    # tear it down (named volumes are kept)
```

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
- **PostgreSQL**: user `postgres`, trust auth, no password.
- **LDAP**: base DN `dc=example,dc=com`, admin `cn=admin,dc=example,dc=com`
  / `admin`, and a service user `uid=strangle,ou=people,dc=example,dc=com` /
  `strangle` (seeded from `ldap/ldif/50-bootstrap.ldif`). Anonymous reads
  are not allowed by the image's ACLs — bind as admin or the service user.
- **Keycloak**: admin `admin` / `admin` (console on `http://127.0.0.1:8080`),
  master realm.
- **Nodes**: user `abc`, passwords `node-1-password` / `node-2-password` /
  `node-3-password` / `node-4-password` (sshd listens on 2222 inside the
  container, mapped to 2201/2202/2203/2204 on the host).

## SSH key for strangle

A shared Ed25519 keypair lives in [`ssh/`](ssh/README.md): the public key is
bind-mounted to `/home/abc/.ssh/authorized_keys` on all four nodes, so strangle
can dial every node with the key instead of the per-node passwords (passwords
are per-node, but a playbook's static `options.ssh.password` is a single value,
so key auth is the practical choice for multi-host playbooks). The private key
is loaded into the `ssh_keys` table — one row per project — by the SQL scripts
in `ssh/` (SQLite and PostgreSQL variants), run after the server has started
once so the projects exist.

## Running the integration tests

The Vault code paths are covered by env-gated tests:

- `common/vault` (live AppRole + KV round trip, token cache under `-race`)
- `tests/integration/api` (vault-type secret creation, path updates and
  value resolution through the API)

They skip unless the environment is configured:

```sh
export STRANGLE_TEST_DSN='postgres://postgres@127.0.0.1:5432/postgres'
export STRANGLE_TEST_VAULT_ADDR='http://127.0.0.1:8200'
export STRANGLE_TEST_VAULT_ROLE_ID='<printed by make start-deps>'
export STRANGLE_TEST_VAULT_SECRET_ID='<printed by make start-deps>'

go test ./common/vault/... ./tests/integration/api/
```

The `STRANGLE_TEST_VAULT_*` variables are not needed for any other test, and
without them the Vault tests skip silently.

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
docker volume rm docker-compose_postgres-data docker-compose_ldap-data docker-compose_ldap-config
```

(`make start-deps` runs compose without `-p`, so the project — and therefore
the volume names — is `docker-compose`. An explicit `-p <name>` changes them to
`<name>_postgres-data` and so on.)
