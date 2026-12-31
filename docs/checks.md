# Check and package Gleanleaf

Run commands from the repository root with Go 1.27.5 or newer, a C compiler
and Node.js 24. `make check` runs Go tests and vet, checks generated
[OpenAPI types](backends.md#update-native-types) and tests the backend adapters.

## Compare the three APIs

Use a checkout that includes engine, source, ai and compat. The script needs
only the Python 3.10 or newer standard library.

```sh
go build -o "$(pwd)/gleanleaf" ./cmd/gleanleaf
python3 checks/interop.py ./gleanleaf
```

With an existing binary, substitute its path in the second line. Expect four
`PASS` lines and exit status 0. On failure, read the last error and the stack
trace above it.

The script starts `gleanleaf serve` three times on temporary ports on
`127.0.0.1`. The first two runs share a temporary directory and database.
The third starts fresh. The script generates a password, sets a separate
`HOME` and excludes personal environment settings. All reads and writes go
through HTTP. The OPML contains one newsletter subscription and the script
generates both messages. It needs no external site or mailbox.

1. Sign in with Basic on the native API and send `X-Reader: 1` on writes.
   Import OPML and upload Control and Target as EML. Verify the fixture folder
   `研究/A & B`, subscription name, type, interval and two unread articles.
2. Sign in through Google Reader ClientLogin and Fever API key authentication.
   Compare feed names, article membership, titles, body excerpts, read status
   and stars across all three APIs after every change. Control must stay intact.
3. Mark Target read with the Google Reader item ID, write token and `edit-tag`.
   Star it with its Fever ID. The native unread count must fall from two to one.
4. Restart and sign in again. Compare full native feeds and articles and both
   compatibility IDs for Target. Resume from the cursor before the star to see
   that change. Clear both flags with one native PATCH and expect two unread.
5. Export OPML and import it into the independent database. Compare names,
   folders, types and intervals. Expect zero articles and zero unread.

Sync starts at `/api/v1/sync?cursor=0&limit=1`. Each page holds at most one
record and each nonempty page must advance the cursor. Compare the initial
feed and both articles, then resume from the previous cursor after each edit
to check Target's complete latest value. One extra request per round must
return no duplicates.

This check skips external RSS fetches, device tokens, deletions, the
[offline cache](offline.md), third-party clients and performance. See also
[Newsboat](newsboat.md), [FreshRSS](freshrss.md) and [browser tests](web.md#browser-tests).

## Database tests

Tests use temporary SQLite databases by default. On Linux, CI sets
`TMPDIR=/dev/shm` for the Go tests and `checks/interop.py` so their temporary
databases live in memory. The CI PostgreSQL container uses a separate tmpfs
mount at `/var/lib/postgresql`. These databases are disposable. Keep databases
for [long-running services](deployment.md) on persistent disk.

To test PostgreSQL locally, set
`GLEANLEAF_TEST_POSTGRES` to a disposable local database and run
`go test -count=1 -race ./...`. Each test creates its own schema. Never use production.

The SQLite capacity test uses 150 sources and 3,000 synthetic articles.
On Linux, repeat it twice on a memory filesystem to exclude disk latency.
Timing excludes network fetches and does not predict physical disk writes.

```sh
go test -exec "env TMPDIR=/dev/shm" ./internal/engine -run TestCapacitySQLite -count=2 -v
```

## Package

Run `make package` in a clean Linux x86-64 Git worktree with GNU Make, npm,
zip, sha256sum and static C libraries installed. The [Makefile](../Makefile)
writes `dist/gleanleaf-source.zip` from `git archive` of HEAD, the static
`gleanleaf-web.zip`, `gleanleaf-linux-amd64` with the site embedded,
`openapi.json` and `SHA256SUMS`. See [Docker deployment](deployment.md)
and [Tauri builds](tauri.md) for other targets.

## Publish and release the service

Pull requests and merge groups run Checks. On a push to `main`, Publish runs
Checks once, then pushes the Go server with the embedded web reader to
`ghcr.io/progamesigner/gleanleaf:sha-<short SHA>` for Linux
amd64 and arm64. The short SHA uses the first seven characters of the commit ID.

1. Set `VERSION` without the leading `v`. Commit the change as `Release vX.Y.Z`.
2. Wait for Publish to succeed on that exact commit on `main`. Create a signed
   tag with `git tag -s vX.Y.Z <commit> -m vX.Y.Z` and push only that tag.
3. Release checks the tag target, version, Publish run and presence of a PGP or
   SSH signature block. It does not verify the signature cryptographically.
   It rejects existing releases and stable versions older than a published
   stable release. Otherwise it tags the existing digest and creates a GitHub
   Release. Add a bulleted changelog to the generated notes.

A stable release updates `X.Y.Z`, `X.Y` and `latest`, plus `X` for major versions
above zero. A prerelease such as `v0.1.0-rc.1` updates only `0.1.0-rc.1`.
The workflows publish no standalone binaries and do not deploy the service.
