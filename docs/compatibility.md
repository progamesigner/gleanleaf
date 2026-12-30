# Connect another reader to Gleanleaf

For Google Reader use the server root, such as `http://127.0.0.1:8080`.
For Fever use `http://127.0.0.1:8080/fever/`. Both use `reader` and
`GLEANLEAF_PASSWORD`. Use HTTP only locally. Protect the Fever API key like
a password because it can sign you in directly.

Both protocols share feeds, articles, read status and stars through the
[native handlers](api.md). Compatibility endpoints reject native device
tokens and turn off with an empty password. POST accepts URL-encoded or
multipart forms up to 1 MiB. Data comes back as JSON. Login, Google token
and ordinary Google write responses use plain text.

## Google Reader

1. POST `/accounts/ClientLogin` with `Email=reader` and `Passwd`. Take the
   value following `Auth=`. Login failure returns HTTP 403.
2. Prefix subsequent paths with `/reader/api/0/` and send
   `Authorization: GoogleLogin auth=<Auth>`. Authentication failure returns
   HTTP 401. Sign in again after a server restart.
3. GET `token` for a write token. POST writes with `T`. Missing or invalid
   tokens return HTTP 403. Success returns `OK` except for quickadd, which
   returns JSON.

| Read path | Result |
| --- | --- |
| `user-info` | One user with ID `1` |
| `subscription/list` | `subscriptions` with `feed/<decimal ID>`, title, URL and categories |
| `tag/list` | Stars and folders containing feeds |
| `unread-count` | Counts by feed, folder and reading list. Update time comes from the last successful fetch. |
| `stream/contents/<stream>` or `stream/contents?s=…` | `items` with body in `summary.content`, links, categories and origin |
| `stream/items/ids?s=…` | `itemRefs` with decimal string IDs, microsecond timestamps and origin |
| `stream/items/contents` | GET or POST with repeated `i`, up to 500 items in input order. Missing articles are skipped. |

Choose `feed/7`, `user/-/label/<full folder name>` or
`user/-/state/com.google/` followed by `reading-list`, `read`, `unread` or
`starred`. The prefix `user/1/` also works. Omitting `s` selects the reading
list. URL-encode folder names and prefer `s` for names containing slashes.
Only full paths match.

Streams and ID lists default to descending article ID. Use `r=o` for ascending
order. Repeat `xt` to exclude streams, for example `xt=user/-/state/com.google/read`.
Set inclusive publication bounds `ot` and `nt` in Unix seconds, with zero
for no bound. `n` defaults to 20 and allows up to 500 bodies or 10,000 IDs.
Keep filters unchanged and pass `continuation` as `c` until the response
omits it.

| Write path | Form and effect |
| --- | --- |
| `edit-tag` | Repeat `i` for up to 10,000 articles. Use `a` to add or `r` to remove full read or starred state names. Adding kept-unread or tracking-kept-unread marks unread. |
| `mark-all-as-read` | Select a stream with `s` and optionally set `ts` in Unix microseconds. |
| `subscription/quickadd` | Send an RSS or Atom URL in `quickadd`. Returns `query`, `numResults` and `streamId`. |
| `subscription/edit` | Add with `ac=subscribe` and `s=feed/<URL>`. Use `s=feed/<ID>` with `ac=edit` or `ac=unsubscribe`. Unsubscribing deletes articles too. |
| `rename-tag`, `disable-tag` | Select a folder with `s`. Rename to `dest` or move feeds out of the folder, respectively. |

Use decimal article IDs or `tag:google.com,2005:reader/item/` followed by
16 hexadecimal digits. Set a subscription title with `t` and one folder
with `a`. On edit, `r` removes the old folder. Sending both moves the feed
to `a`. Gleanleaf discards empty folders and does not support multiple
categories, custom article tags, search, Atom output or site discovery.

## Fever

POST `/fever/?api` or `/fever?api`. Set form field `api_key` to the hexadecimal
MD5 digest of the UTF-8 string `reader:<password>`. Authentication failure
returns HTTP 200 with `auth: 0`. Success includes `api_version: 3`, `auth: 1`
and `last_refreshed_on_time`. Other options go in the query or form.

| Parameter | Effect |
| --- | --- |
| `feeds`, `groups` | Return requested lists and `feeds_groups`. The mapping omits unfiled feeds. Group IDs derive from full folder names. Sync again after renaming. Collisions return HTTP 409. |
| `items` | Return library-wide `total_items` and up to 50 articles, newest ID first by default. `max_id` reads below the bound. `since_id` starts at the smallest greater ID and reads forward. Both exclude the bound. Use one at a time. |
| `with_ids`, `feed_ids`, `group_ids` | Filter items with comma-separated decimal IDs. Multiple filters intersect. |
| `unread_item_ids`, `saved_item_ids` | List all unread or starred IDs separated by commas. |
| `mark=item` | Set `id` and `as=read`, `unread`, `saved` or `unsaved`. |
| `mark=feed`, `mark=group` | Set `id` and `as=read`. Group 0 means all. Optional `before` uses Unix seconds. |

Manage subscriptions and folders in Gleanleaf or Google Reader. Fever returns
empty arrays for `favicons` and `links` and lacks hot links, Sparks and remote refresh.

## Shared limits and tests

Time filters and bulk reads use the only native timestamp, publication time,
at second precision. Missing times count as zero. Cutoffs include the entire
second. Omit a cutoff or use zero for no limit. Bodies contain HTML-escaped
plain text. Authors are blank and site URLs reuse source URLs. Newsletters
may have no URL.

Native pages hold up to 500 articles. Fever totals, reverse pagination and
complete ID lists may scan the whole library. Sync again if articles disappear
during pagination. Batch writes run sequentially and stop at the first error.
Earlier changes persist.

Run `go test -race ./internal/compat` at the module root. An in-memory native
HTTP handler tests login, forwarding, shared state, subscriptions, folders,
errors and pagination both ways without external connections. See also
[Newsboat](newsboat.md) and the [cross-API check](checks.md).

References include [The Old Reader API](https://github.com/theoldreader/api),
FreshRSS's [Google Reader](https://github.com/FreshRSS/FreshRSS/blob/edge/p/api/greader.php)
and [Fever](https://github.com/FreshRSS/FreshRSS/blob/edge/p/api/fever.php)
implementations and [Miniflux's Fever notes](https://miniflux.app/docs/fever.html).
