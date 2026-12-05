## Landlock
* Validating sandboxing
* [x] Whitelist mechanism in configuration file (`sandbox.read_only`, `writable`, `exec_allow`, `etc_allow` in server.yml)

## Secret management
* [x] Declaring secrets per playbook (referencing a JSON-like document name in strangle.yml configuration)
* [x] API for managing these secrets + UI
* [x] ansible-playbook runs < secret ingestion
* [x] Export of secrets (per-project endpoint; bulk run-data export is a separate follow-up)
* [x] Secret removal from diffs

## Secret Rotation
* [x] Add a way to have dynamic "pairs" of secrets/credentials + a rotation workflow. For example, with a DB, having 2 accounts (old and new) for the same DB name, let the clients rotate and pick up the new one (through ansible runs), and measure on the server if the old one is still in use (old account still has connections). If not in use for a given delay (~1 day), drop the old account. — implemented as versioned secrets with generators, an automatic rotation pass and a usage ticker; design in [docs/internal/005-secret-rotation.md](docs/internal/005-secret-rotation.md)
* Look at what Vault/OpenBao could offer on that front.
* Look at possible integrations

## SSH
* [x] Allow mentioning key in configuration file (file path, loaded in DB at startup) — `ssh_keys` in project.yml
* [x] SSH certificate support (generate short-lived certificate on the fly, per run) — `ssh.certificate` with an internal CA or a Vault backend, see [docs/004-ssh.md](docs/004-ssh.md)

## Vault Integration
* [x] For secret management, add Vault/OpenBao integration — server-level `vault` block with AppRole auth and a `vault` secret type whose value lives in KV v2 at a per-secret path (read-only: strangle never writes to Vault); docs in [docs/006-secrets-vault.md](docs/006-secrets-vault.md)
* [x] For SSH certificate generation

## Ansible Inventory
* [x] better integrate the group layer notion (at least display, if possible filters) — the inventory view shows the group layer and the hosts listing filters by group (`group=` query param, UI select)

## Roles management
* [x] Map users/groups into 3 roles:
  - Admin (can do everything)
  - User (can trigger jobs, view, and accept host keys)
  - Viewer (read only)
  - Remove the groups notion from DB, instead just add a mapping Group <-> Role in configuration file (under a dedicated auth section) — `auth.roles` in server.yml; the DB group tables are gone and every API route is role-gated, see [docs/002-authentication.md](docs/002-authentication.md)

## Authz
* [x] Support LDAP-backed auth — `auth.ldap` in server.yml, login endpoint and live test against the docker-compose stack
* [x] Support OAuth2-backed auth — `auth.oauth2` in server.yml (authorization-code flow with a registered client)
* [x] In both cases, provide group mechanism to determine role (search for ldapgroup/group fields). — LDAP group membership and the OAuth2 groups claim both feed the `auth.roles` mapping; with no group information the user-level mapping and the default apply

## Facts leveraging
* [x] Add a way to expose facts about other hosts of the playbook (for example, to have one host declare in a fact "monitoring_url": "http://stuff.local", and another consuming external_fact["host1"]["monitoring_url"] to set up monitoring). — per-playbook `external_facts` in strangle.yml; the worker injects an `external_fact` variable mapping each host of the project to its facts, see [docs/007-facts.md](docs/007-facts.md)

## Encryption at rest
* [x] Encrypt secrets and SSH keys stored in the database with a symmetric key from server.yml (`encryption.key`, AES-GCM base64 key); values are stored with a `strangle:` prefix and legacy plaintext rows pass through unchanged, see [docs/010-encryption-at-rest.md](docs/010-encryption-at-rest.md)
