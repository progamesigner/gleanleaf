# Working on Gleanleaf

Read [README.md](README.md) first. The Go server and web reader live on
`main`. The older `python` branch uses a different database format. Never
point the Go server at a prototype database.

## What good work looks like here

A reader can star an article in Fever, open it in the web reader and mark it
read in Google Reader. Check that all three agree on the article, its flags
and unread counts after a restart. Keep the [compatibility endpoints](docs/compatibility.md)
and [web adapters](docs/backends.md) in mind when changing the native API.

A reader can lose connectivity halfway through a sync. Check what survives
if a page arrives twice, a local edit is still pending or an article disappears
before that edit reaches the server. Save the cursor with the data it covers.
See [offline reading](docs/offline.md).

A failed refresh must leave earlier articles and the last successful fetch
time intact. Check what another worker sees if the first one stops mid-job.

Use synthetic feeds and mail, temporary databases and local test servers.
Keep private URLs, credentials and article contents out of logs and fixtures.
Only an explicit question with [article questions](docs/ai.md) enabled should
send article text to a model.

## How to check a change

- Start a bug fix with a failing test. Use Go 1.27.5 or newer, a C compiler
  and Node.js 24. Run `make check` and `make build` from the repository root.
- Run `python3 checks/interop.py ./gleanleaf` for shared reader state.
  For query or migration changes, check SQLite and a disposable PostgreSQL
  database as described in [checks](docs/checks.md).
- If the API schema changes, [regenerate native types](docs/backends.md#update-native-types).
  Check web changes with the [browser tests](docs/web.md#browser-tests).

## Writing for readers

Keep code and documentation in English and visible UI text in Traditional
Chinese. Update the relevant guide in `docs/` when behavior changes. Keep
the first run in README.md and link to detailed instructions from there.
