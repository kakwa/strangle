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
* [x] Add a way to have dynamic "pairs" of secrets/credentials + a rotation workflow. For example, with a DB, having 2 accounts (old and new) for the same DB name, let the clients rotate and pick up the new one (through ansible runs), and measure on the server if the old one is still in use (old account still has connections). If not in use for a given delay (~1 day), drop the old account. — implemented as versioned secrets with generators, an automatic rotation pass and a usage ticker; design in rotations-and-secret-generation.md
* Look at what Vault/OpenBao could offer on that front.
* Look at possible integrations

## SSH
* [x] Allow mentioning key in configuration file (file path, loaded in DB at startup) — `ssh_keys` in project.yml
* [x] SSH certificate support (generate short-lived certificate on the fly, per run) — `ssh.certificate` with an internal CA or a Vault backend, see docs/ssh-transport.md

## Vault Integration
* For secret management (import & export), add Vault/OpenBao integration
* [x] For SSH certificate generation

## Ansible Inventory
* better integrate the group layer notion (at least display, if possible filters)

## Roles management
* Map users/groups into 3 roles:
  - Admin (can do everything)
  - User (can trigger jobs, view, and accept host keys)
  - Viewer (read only)
  - Remove the groups notion from DB, instead just add a mapping Group <-> Role in configuration file (under a dedicated auth section)

## Authz
* Support LDAP-backed auth
* Support OAuth2-backed auth
* In both cases, provide group mechanism to determine role (search for ldapgroup/group fields).

## Facts leveraging
* Add a way to expose facts about other hosts of the playbook (for example, to have one host declare in a fact "monitoring_url": "http://stuff.local", and another consuming external_fact["host1"]["monitoring_url"] to set up monitoring).
