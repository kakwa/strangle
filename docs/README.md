---
id: index
title: 'Documentation'
slug: /
---

# Documentation

This documentation follows the [Diátaxis](https://diataxis.fr/) framework:
practical guides to get started and solve specific goals, exhaustive reference
information, and an understanding of how Strangle works under the hood.

## Strangle Setup

- [Demo setup](./000-demo-setup.md) — the smallest possible Strangle: one
  server, one project and a playbook that pushes a file into `/tmp/`.
- [Set up Base Strangle Server](./010-howto-server-setup.md) — the real
  `server.yml`: database (PostgreSQL or SQLite), auth, workers, retention, TLS.
- [Set up an Ansible project](./011-howto-project-setup.md) — register a
  project and declare its playbooks.
- [Set up local authentication](./014-howto-local-auth.md) — create and manage
  local login accounts.
- [Set up OIDC authentication](./012-howto-oidc-auth.md) — OAuth2/OIDC login
  with group-to-role mapping.
- [Set up LDAP authentication](./013-howto-ldap-auth.md) — LDAP login with
  group-to-role mapping.
- [Set up SSH](./015-howto-ssh.md) — deploy keys, host-key policies,
  short-lived certificates, cloud-init bootstrap.
- [Manage secrets](./016-howto-secrets.md) — store, rotate and consume
  secrets from playbooks.
- [Set up Vault secrets](./017-howto-vault-secrets.md) — Vault/OpenBao KV v2
  backend for secret values.
- [Troubleshoot sandboxing](./018-howto-sandbox-troubleshooting.md) — Landlock
  worker isolation and its allowlist parameters.

## Reference

- [server.yml](./020-reference-server-yml.md) — every server
  configuration key: settings, database, encryption, auth, roles, sandbox,
  retention, vault.
- [project.yml](./021-reference-project-yml.md) — project list,
  paths, template vars, git sync, retention, SSH keys.
- [strangle.yml](./022-reference-strangle-yml.md) — playbooks,
  schedules, run options, templating.
- [SSH](./023-reference-ssh.md) — transport options, key sources,
  host-key policies, certificate backends.
- [Secrets](./024-reference-secrets.md) — endpoints, storage,
  masking, rotation, tickers.
- [Facts](./025-reference-facts.md) — stored per-host facts and
  cross-host `external_facts`.
- [HTTP API](./026-reference-api.md) — Swagger UI and the OpenAPI
  document.
- [API error model](./999-problems.md) — RFC 9457 problem documents and their
  type URLs.

## Internals

- [Architecture](./internals/001-architecture.md) — processes, jobs, secrets,
  shutdown.
- [Code layout](./internals/002-code-layout.md) — package map.
- [Database schema](./internals/003-database-schema.md) — tables and
  relationships.
- [List responses and pagination](./internals/004-api-pagination.md) — list
  envelope and cursors.
- [Secret rotation](./internals/005-secret-rotation.md) — companions and
  lifecycle.

## HTTP API

The versioned API lives under `/api/v1` and powers both the web UI and
external integrations. Its interactive reference is the Swagger UI served by
the server at `/api/docs`, backed by the OpenAPI document generated with
`make swag` — see the [HTTP API reference](./026-reference-api.md).

Strangle is GPL-3.0-or-later; see [LICENSE](https://github.com/kakwa/strangle/blob/main/LICENSE).
