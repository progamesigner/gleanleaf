# Gleanleaf 拾頁

Gleanleaf is a feed reader for one person. Subscribe to RSS and Atom feeds,
watch a public page for changes or import newsletters from your mail client.
The built-in web reader and [Google Reader and Fever clients](docs/compatibility.md)
share the same articles, read status and stars.

## Get started

Check out the [`main` branch](https://github.com/progamesigner/gleanleaf/tree/main)
of `github.com/progamesigner/gleanleaf`. Run `make build` with Go 1.27.5 or
newer, a C compiler, GNU Make, Node.js 24 and npm. This builds `./gleanleaf` with
the web reader inside. You can also [run with Docker Compose](docs/deployment.md)
or use the [packaged Linux x86-64 binary](docs/checks.md#package).

Open Bash in the directory where you want to keep your data. Put the binary
there and run the following commands. For the packaged binary, run
`chmod +x ./gleanleaf-linux-amd64` first and use `./gleanleaf-linux-amd64 serve`
on the last line.

```bash
umask 077
IFS= read -rsp 'Gleanleaf password ' GLEANLEAF_PASSWORD
echo
export GLEANLEAF_PASSWORD
./gleanleaf serve
```

Open [Gleanleaf](http://127.0.0.1:8080/) and sign in as `reader` with the
password you just entered. Gleanleaf stores your library in
`instance/gleanleaf.sqlite3` under the current directory. Press Ctrl+C to
stop it. Set the password again in each new shell. Anyone who can reach the
server can download the web app and icons. Reading feeds and articles requires
a login.

**Coming from the [Python prototype](https://github.com/progamesigner/gleanleaf/tree/python)?**
Keep its database. The Go
version uses a different format and has no converter. Export OPML from the
prototype and import it into a fresh Go database. OPML carries subscription
settings, folders and refresh intervals. Only a [database backup](docs/backup.md)
preserves articles, read status, stars and devices.

## Everyday use

- Feeds refresh every hour by default. Choose an interval from 5 to 525600
  minutes or queue a refresh immediately.
- To watch part of a page, enter a CSS selector. Gleanleaf skips consecutive
  copies of the same text. If the page changes and then reverts, you get a
  record of both changes.
- Save one message as an `.eml` file in your mail client and import it as a
  newsletter. You can delete individual newsletter articles. Removing any
  subscription deletes all its articles.

## Documentation

- [Run the server](docs/deployment.md) covers storage, proxies, refresh jobs and Kubernetes.
- [Back up and restore](docs/backup.md) walks through SQLite and PostgreSQL recovery.
- [Connect the web reader](docs/web.md) to Gleanleaf or [another service](docs/backends.md).
- [Read offline](docs/offline.md) and sync changes with the [native API](docs/api.md).
- [Connect other readers](docs/compatibility.md) lists the Google Reader and Fever operations.
- [Ask about an article](docs/ai.md) explains what leaves the server when you ask a question. This is off by default.
- [Build the Tauri app](docs/tauri.md) for desktop or mobile.

## Development

From the repository root, you can build the API without building the web app.
A development binary reads `web/build` from its working directory. The
`web` build tag embeds the site.

```sh
go build -o gleanleaf ./cmd/gleanleaf
make check
python3 checks/interop.py ./gleanleaf
make build
```

See [checks and packaging](docs/checks.md) for prerequisites, database tests
and expected results. Try the [browser tests](docs/web.md#browser-tests),
[Newsboat against Gleanleaf](docs/newsboat.md) or
[Gleanleaf against FreshRSS](docs/freshrss.md) to exercise each client.

## License

Gleanleaf’s original code is licensed under the [Apache License 2.0](LICENSE).
The project reserves trademark rights in the Gleanleaf name and logo.
Third-party components retain their original licenses.
