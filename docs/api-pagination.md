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

Affected endpoints:

- `GET /api/v1/orgs`
- `GET /api/v1/orgs/{org}/collections`
- `GET /api/v1/orgs/{org}/collections/{collection}/hosts`
- `GET /api/v1/orgs/{org}/collections/{collection}/playbooks`
- `GET /api/v1/orgs/{org}/collections/{collection}/runs`
- `GET /api/v1/orgs/{org}/collections/{collection}/tokens`
- `GET /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/hosts/{host}/runs`
- `GET /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/hosts/{host}/hostkeys`

Detail endpoints (`GET .../orgs/{org}`, `.../collections/{collection}` and
`.../runs/{run}`) keep returning a single object.
