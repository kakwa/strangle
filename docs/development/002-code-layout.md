---
id: dev-code-layout
title: 'Code layout'
slug: /development/code-layout
---

# 002. Code layout

Go uses an MVC-style split: `api` is HTTP, `controller` is application logic, `model` is persistence. UI assets are embedded in the server binary.

```text
cmd/strangle-server/  entrypoint, worker subcommand, user provisioning, shutdown
api/                  Echo, auth middleware, routes, generated OpenAPI
auth/                 accounts, sessions, tokens, roles, LDAP/OAuth2
controller/
  ansible_playbook_wrapper/  embedded CPython runner and result recording
  project_manager/           git projects via go-git
  housekeeping/              retention, host cleanup, rotation
  jobmanager/                worker pool
  jobprotocol/               master/worker RPC types
  jobqueue/                  cron and River queue
  jobworker/                 worker-side JSON-RPC
  sandbox/                   Landlock worker isolation
  ssh/                       SSH, certificates, host-key policies
model/          GORM store and value types
config/         YAML loading and samples
utils/
  cipher/       AES-GCM at-rest encryption (`strangle:`-prefixed values)
  logging/      zap logger and gorm logger
  redact/       secret masking
  vault/        AppRole and KV/SSH helpers
ui/             React + Mantine (Vite, go:embed)
tests/          integration, helpers, examples, sandbox validation
docker-compose/ Vault, PostgreSQL, LDAP, Keycloak, SSH nodes
```

Responsibilities:

- **`api`** handles routing, auth, request/response types, pagination and OpenAPI.
- **`jobqueue`** reconciles cron into River jobs; **`jobmanager`** supervises workers; **`jobworker`** executes a run on the worker side.
- **`ansible_playbook_wrapper`** embeds CPython/Ansible and records output and task results.
- **`project_manager`** performs git operations with go-git and reloads project config.
- **`ssh`** builds one manager per playbook scope with certificate and host-key providers.
- **`model`** is the only database layer; **`utils/vault`** is shared by vault secrets and SSH certificates.
- **`utils/cipher`** encrypts secret values and SSH key material at rest (AES-GCM, `strangle:`-prefixed); **`model`** applies it on read and write. The key is required in `server.yml`.
- **`config`** loads and validates YAML and resolves relative paths.

See [architecture](./001-architecture.md), [database schema](./003-database-schema.md) and [API pagination](./004-api-pagination.md).
