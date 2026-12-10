---
id: reference-api
title: 'HTTP API reference'
---

# HTTP API reference

Strangle exposes a versioned REST/JSON API under `/api/v1`. It powers the web
UI and is meant for external integrations too: CI webhooks, secret tickers,
automation.

## Where to read it

- **Interactive Swagger UI** — a running server serves the reference at
  `/api/docs` (for example `http://localhost:8080/api/docs`), backed by the
  machine-readable spec at `/api/v1/openapi.json`.
- **Static OpenAPI document** — the same spec is published with this site as
  [swagger.json](/api/swagger.json), regenerated on every documentation
  build.

## Conventions

- Every endpoint lives under `/api/v1`; authenticated requests carry an
  `Authorization: Bearer <token>` header (tokens are managed per user in the
  UI, or with `strangle-server` for local accounts).
- Errors are RFC 9457 problem documents; every type URL is documented in the
  [API error model](./999-problems.md).
- List endpoints return a cursor-paginated envelope; see
  [List responses and pagination](./internals/004-api-pagination.md).
- The API serves the embedded web UI as well; see the
  [server reference](./020-reference-server-yml.md) for `listen_addr` and TLS.

## Regenerating the document

The OpenAPI document is generated from `swag` annotations in the source code:

```sh
make swag # regenerates api/docs/{docs.go,swagger.json,swagger.yaml}
```

The server embeds the generated module at build time (`make build` runs `swag`
first), so annotations and the served spec never drift.
