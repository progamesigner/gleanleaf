# Read offline

Follow the [web sign-in steps](web.md#read-offline) before disconnecting.
The browser or WebView needs IndexedDB, Web Crypto and Web Locks in a secure
context such as HTTPS or localhost. Call `createSync(backend, config)` only
when the reader opts in on a native Gleanleaf server. Google Reader and Fever
use their regular backends.

## Sync changes

Call `await sync()` on login, reconnect and manual refresh. Finish the first
sync online. During a network outage the original credentials or device token
can unlock the cache. Show an error if the server rejects authentication.

Each sync resumes [GET /api/v1/sync](api.md#sync-a-library) at the last saved
cursor, up to 500 changes per page. One transaction updates the cursor, articles,
feeds and pending changes together so interrupted downloads can resume.

- `request('feeds')`, `request('articles')` and `request('articles/123')` always
  read locally. Lists use descending article ID and accept `feed`, `folder`
  (including subfolders), `unread`, `starred`, `offset` and `limit`. Unread
  counts include pending edits.
- `request('articles/123', 'PATCH', { read: true, starred: false })` accepts
  either field or both. It returns after the local write and tries to sync in
  the background. The last local edit wins per article and field. Sync downloads
  server changes first, then resends unconfirmed fields. `pending()` counts
  articles waiting to send.
- A deletion removes the article and its pending edits. Deleting a feed
  removes its articles. A 404 during replay also drops the article. Other
  errors leave changes queued for the next sync.

Other operations need a connection. Sync again after editing feeds, importing
or deleting. A manual refresh runs in the background on the server, so you
may need another sync later. This module caches neither the app nor external images.

## Clear local data

The server URL, username and credential identify a cache. PBKDF2 derives a
key from the credential and a random local salt. AES-GCM encrypts each record.
IndexedDB stores no password, device token or decryption key. Record types,
numeric IDs and sizes remain visible. Offline clients cannot detect revocation.

Changing the password or token opens a new cache. Before switching, sync,
check that `await pending()` returns zero and call `await clear()` for the
current account and credential. Clearing discards unsent edits. Browsers may
also evict site data under storage pressure. Opening the cache loads full
articles into memory.

## Test in Chromium

From `web/` with TypeScript, Playwright and Chromium installed, run
`node --test src/lib/sync/browser.test.mjs`. The test mocks requests through
the native adapter, writes real IndexedDB records and reloads the page to
check offline reads and replay.
