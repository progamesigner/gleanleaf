# Use the native API

All paths below start with `/api/v1`. Run `./gleanleaf openapi` to print
the OpenAPI 3.0 JSON without opening a database.

Use HTTP Basic or `Authorization: Bearer <device-token>`. Include `X-Reader: 1`
on writes. Errors have the form `{"error":"message"}`. Upload files in the
multipart field `file`. The entire request must fit within 10 MiB.

Sign in with Basic to add or revoke devices in settings. Copy the full token
when you create it. Gleanleaf shows it once and stores only its digest.
Changing the password leaves device tokens valid.

## Page through articles

`GET /articles?unread=1&limit=50` returns unread articles in descending ID
order. If the last ID is 51, request `GET /articles?unread=1&limit=50&before_id=51`
for the next page. Keep the filters unchanged. Only IDs below 51 qualify,
even if new articles arrive or another device marks earlier articles read.
Reload the first page to see new arrivals.

`before_id` must be a positive integer. The default `limit` is 50 (1–500).
You can still use `offset` to skip rows after filtering, but changes to the
list between requests can cause gaps or duplicates.

## Sync a library

Start with `GET /sync?cursor=0&limit=500`. Apply the whole page before
saving its returned `cursor`. While `more` is true, request the next page
with that cursor. Each feed or article has only its latest change. When
`deleted` is true, remove the local record identified by `entity` and `id`.
The server keeps deletion records indefinitely.

See [offline reading](offline.md) for the browser's local writes and
[article questions](ai.md) for the optional `ask` endpoint.
