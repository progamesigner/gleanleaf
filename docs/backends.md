# Connect the web reader to a service

The static site can contact a server directly. Enter its final HTTPS URL
to avoid redirects. Use HTTP only for local tests. The [Tauri app](tauri.md)
requires a full URL.

| Kind | Example base | Credentials |
| --- | --- | --- |
| `gleanleaf` | `https://reader.example.org` | `reader` and `GLEANLEAF_PASSWORD`, or a device token in `token` |
| `google` | `https://rss.example.org/api/greader.php` | Google Reader compatible service API credentials |
| `fever` | `https://rss.example.org/api/fever.php` | Fever compatible service API credentials |

Google Reader names the protocol. Never enter your Google account details.
In FreshRSS enable API access and set an API password. Fever derives an MD5
API key from the credentials. Treat it like a password because it grants access.

With a blank base in the browser, Gleanleaf uses same-origin `/api/v1`,
Google Reader starts at the site root and Fever uses `/fever/`. For a custom
Fever URL keep any required trailing slash and omit `?api`. The adapter adds
query parameters.

## Browser and desktop requests

Browser fetch omits cookies and refuses redirects. Across origins the API
must allow the site's Origin and answer OPTIONS preflights. On Gleanleaf,
set `GLEANLEAF_ORIGIN` to the full origin, such as `https://read.example.org`.
Allow GET, POST, PATCH, DELETE and the Authorization, Content-Type and
X-Reader headers as needed. Fever and ClientLogin forms still need
`Access-Control-Allow-Origin` for readable responses even without a preflight.

For `無法連線`, inspect preflights, CORS, certificates and redirects in browser
developer tools. Several failures look alike. HTTP errors expose `error.status`.
Connection failures throw `TypeError`.

Tauri 2 calls `backend_request` through `@tauri-apps/api/core`. The desktop
app checks the URL, path and method. Tests and other runtimes can override
either default with a fetch-compatible `config.transport`.

## Proxy a service without CORS

Place this inside the HTTPS Nginx `server` block serving the site. Replace
`rss.example.org` with a fixed FreshRSS host and verify the CA file path.
Set the web reader's base to `https://read.example.org/google` or
`https://read.example.org/fever`. Only administrators should choose the
upstream. Never accept a target URL from the user.

```nginx
root /srv/gleanleaf/web/build;
location / {
    try_files $uri $uri/ /index.html;
}

proxy_ssl_server_name on;
proxy_ssl_verify on;
proxy_ssl_trusted_certificate /etc/ssl/certs/ca-certificates.crt;
proxy_set_header Host rss.example.org;
proxy_set_header Cookie "";
proxy_hide_header Set-Cookie;

location /google/ {
    proxy_pass https://rss.example.org/api/greader.php/;
}
location = /fever {
    proxy_pass https://rss.example.org/api/fever.php;
}
```

The proxy can read login details. Use a trusted host and keep request bodies
and Authorization headers out of logs.

## Use the adapters

```ts
import { createBackend, type Article } from '$lib/backends'

const client = createBackend({kind: 'gleanleaf', base: '', username: 'reader', password})
const rows: Article[] = await client.request('articles?unread=1&offset=0&limit=50')
if (rows.length) await client.request('articles/' + rows[0].id, 'PATCH', {read: true})
```

All three adapters list feeds and articles, filter by feed or folder and
toggle read status and stars. External articles may contain only summaries.
Treat content as untrusted HTML. Sanitize it or convert it to plain text
before display.

Gleanleaf uses native paths, imports `FormData` and exports a `Blob`.
Only its adapter edits existing feeds, refreshes manually, handles OPML and
newsletters, deletes newsletter articles, syncs and accepts questions.
Check `status` for [AI availability](ai.md).

`capabilities.subscriptions` indicates support for adding and removing feeds.
Google Reader accepts `POST feeds` with `url` and optional `title` and `folder`,
and `DELETE feeds/{id}`. Reload after adding because the server may omit the
ID. Manage Fever subscriptions at the original service.

Google Reader numeric IDs belong to one client instance. Load the list before
reading or changing an article. Fever needs positive JavaScript safe integer
IDs. Both adapters show only the first category. Changing read status and
stars together takes two requests. Reload after a partial failure.

External lists start at the beginning on each call, page with `continuation`
or `max_id`, then apply `offset` and `limit` after filtering. Deep pages cost
more requests. New articles and state changes during a read can cause gaps
or duplicates. Fever uses `with_ids` for up to 50 articles per batch. Its
first feed load maps unread articles to feeds and reuses that mapping later.
Large unread counts slow the first load.

## Test the adapters

From the repository root with Node.js 24 run
`node --test web/src/lib/backends/index.test.ts`. Independent HTTP fixtures
cover all three protocols without a login. Run `npm run check` in `web/` for
type checking. See also the [FreshRSS integration test](freshrss.md).

Protocol references include the [FreshRSS Google Reader guide](https://freshrss.github.io/FreshRSS/en/developers/06_GoogleReader_API.html),
the [Google Reader](https://github.com/FreshRSS/FreshRSS/blob/edge/p/api/greader.php)
and [Fever](https://github.com/FreshRSS/FreshRSS/blob/edge/p/api/fever.php)
implementations and [Miniflux's Fever guide](https://miniflux.app/docs/fever.html).

## Update native types

Git tracks `native.generated.ts` so frontend development needs only Node.js
and npm. The UI and external adapters import `Feed` and `Article` through
the existing backends entry point.

From the repository root, the first command updates types. The second checks
for differences in CI and exits nonzero if OpenAPI fields, required status
or enum changes alter the generated file.

```sh
go run ./cmd/gleanleaf openapi | node web/src/lib/backends/types.mjs --write
go run ./cmd/gleanleaf openapi | node web/src/lib/backends/types.mjs --check
```

With an exported schema in `web/openapi.json`, run
`node src/lib/backends/types.mjs --check < openapi.json` from `web/`.
Replace `--check` with `--write` to update the file.
