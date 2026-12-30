# Test the web reader against FreshRSS

On 2026-12-29 the test ran on Ubuntu 26.04.1 with Node.js 24.24.0, PHP CLI
8.5.14, PDO SQLite 3.46.1 and [FreshRSS 1.31.1](https://github.com/FreshRSS/FreshRSS/releases/tag/1.31.1).
It imported [`web/src/lib/backends/index.ts`](https://github.com/progamesigner/gleanleaf/blob/9e92ed4a8ec30cde09612da8a408f8214a99df12/web/src/lib/backends/index.ts)
directly at Git blob
`4620a9af6eaf40a82093002712b0917b39095af8`.

Google Reader and Fever both passed login, wrong-password rejection, feed
and unread counts, article content and timestamps, unread, feed and folder
filters, starred lists and ordering across pages. Each protocol set and
cleared read and starred flags. After each write a fresh connection on the
other protocol checked article state and unread counts.

Initially Fever returned Post 50 for `articles?limit=1`. Sending
`max_id=9223372036854775807` on the first request returned Post 105, all
105 posts newest first and Posts 6, 5 and 4 for `offset=99&limit=3`.

## Reproduce the test

Start at the repository root with compatible versions and PHP extensions
PDO SQLite, cURL, DOM, mbstring and SimpleXML. Use only the official source
in a fresh temporary directory. These commands disable updates and default
feeds and seed two synthetic feeds and 105 articles directly into empty
SQLite storage. Never use an existing database.

```sh
set -eu
repo=$PWD
cd "$(mktemp -d)"
curl -fsSL https://codeload.github.com/FreshRSS/FreshRSS/tar.gz/refs/tags/1.31.1 -o fresh.tgz
echo '7d6ac5ee01cd7fc243f3bbac9eaa009748ff69f614bc140cca8bc886c836f47e  fresh.tgz' | sha256sum -c -
tar xzf fresh.tgz
cd FreshRSS-1.31.1
php cli/do-install.php --default-user=demo --base-url=http://127.0.0.1:18971 \
  --api-enabled --disable-update --db-type=sqlite
php cli/create-user.php --user=demo --password=demo-login --api-password=demo-api --no-default-feeds
node "$repo/interop/seed.mjs" data/users/demo/db.sqlite
php -S 127.0.0.1:18971 -t p
```

From the repository root in a second terminal, run

```sh
node interop/check.mjs
```

Stop PHP with Ctrl+C in the first terminal afterward. To load the adapter
from a sibling `gl-clients` worktree, use
`node interop/check.mjs ../../gl-clients/web/src/lib/backends/index.ts`.
Relative module paths resolve from `interop/check.mjs`.

Expect list results for both protocols, four cross-protocol checks, two
wrong-password tests and exit status 0. Node fetch calls the actual FreshRSS
HTTP API. Article details reuse the list cache. The test skips subscription
changes, RSS fetching, browser CORS and Tauri transport.
