# List responses and pagination

Every API endpoint that lists resources answers with the same envelope:

```json
{
  "data": [
    { "id": 99, "title": "Understanding REST Pagination", "created_at": "2026-11-20T10:15:00Z" },
    { "id": 98, "title": "Designing Stable APIs", "created_at": "2026-11-19T08:42:00Z" }
  ],
  "_links": {
    "limit": 2,
    "has_more": true,
    "self": "https://api.example.com/api/v1/articles?limit=2&status=published&cursor=eyJpZCI6MTAwfQ",
    "first": "https://api.example.com/api/v1/articles?limit=2&status=published",
    "next": "https://api.example.com/api/v1/articles?limit=2&status=published&cursor=eyJpZCI6OTh9",
    "prev": "https://api.example.com/api/v1/articles?limit=2&status=published&cursor=eyJpZCI6OTksImRpciI6InByZXYifQ",
    "next_qs": { "limit": "2", "status": "published", "cursor": "eyJpZCI6OTh9" },
    "prev_qs": { "limit": "2", "status": "published", "cursor": "eyJpZCI6OTksImRpciI6InByZXYifQ" }
  }
}
```

`data` is always an array, even when empty. `_links.next` and `_links.prev`
are empty strings when that page does not exist; their `*_qs` maps are empty
then as well. `has_more` reports whether a page follows the current one.

`cursor` is opaque. It is base64url-encoded JSON carrying the key of the first
or last item of a page; `"dir": "prev"` asks for the page before that item.
Clients must not build cursors themselves — pass back `next_qs` or `prev_qs`
(or the `next`/`prev` URLs) unchanged. All other query parameters are preserved
in the links.

`limit` defaults to 50 on most endpoints (10 for host run history) and is
capped at 200. A missing parameter uses the default; a non-positive or
non-numeric value is rejected with HTTP 400.

The host and playbook listings accept an optional `match` parameter: a
case-insensitive substring matched against the resource name. Filtering happens
before pagination, so cursors cover only matching records and `match` is
preserved in `first`/`next`/`prev` links. For example,
`GET .../hosts?match=web-` returns every host whose name contains `web-`.

Host entries also carry `last_run` (the newest recap across all playbooks) and
`last_runs`, keyed by playbook name. A client can therefore filter hosts by
playbook from the list response without one run-history request per host.

Affected endpoints:

- `GET /api/v1/orgs`
- `GET /api/v1/orgs/{org}/collections`
- `GET /api/v1/orgs/{org}/collections/{collection}/hosts`
- `GET /api/v1/orgs/{org}/collections/{collection}/playbooks`
- `GET /api/v1/orgs/{org}/collections/{collection}/runs`
- `GET /api/v1/orgs/{org}/collections/{collection}/tokens`
- `GET /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/runs`
- `GET /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/runs/{run}/tasks`
- `GET /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/hosts/{host}/runs`
- `GET /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/hosts/{host}/runs/{run}/tasks`
- `GET /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/hosts/{host}/hostkeys`

Detail endpoints (`GET .../orgs/{org}`, `.../collections/{collection}`,
`.../runs/{run}`, `.../playbooks/{playbook}/runs/{run}` and
`.../hosts/{host}/runs/{run}`) keep returning a single object.

## Manual triggers

`POST .../playbooks/{playbook}/runs` queues a run of the whole playbook;
`POST .../playbooks/{playbook}/hosts/{host}/runs` queues one restricted to the
URL host. Both accept an optional JSON body with `comment`, `check` and
`limit` (the host-scoped endpoint ignores `limit`) and answer `202 Accepted`
with the new `run_id`. The comment and host limit are stored with the run and
appear in both list summaries and detail responses.
