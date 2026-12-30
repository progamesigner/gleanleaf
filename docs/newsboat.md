# Test Gleanleaf with Newsboat

Newsboat uses [FreshRSS mode](https://newsboat.org/releases/2.38/docs/newsboat.html#_freshrss)
to sync with Gleanleaf over Google Reader. Set `freshrss-url` to the server
root, such as `http://127.0.0.1:8080`. Omit FreshRSS's `/api/greader.php`.

## Run the test

On Linux use Python 3.9 or newer, Newsboat and a built Gleanleaf binary.
From the repository root, adjust both paths as needed.

```sh
python3 readercheck/smoke.py ./gleanleaf "$(command -v newsboat)"
```

On Ubuntu 26.04 amd64 with the universe package index and other runtime
libraries available, you can download and unpack Newsboat without installing
it or using root.

```sh
server="$PWD/gleanleaf"
testfile="$PWD/readercheck/smoke.py"
(
  set -e
  work=$(mktemp -d)
  cd "$work"
  apt download newsboat libstfl0
  for package in ./*.deb; do dpkg-deb -x "$package" .; done
  LD_LIBRARY_PATH="$work/usr/lib" python3 "$testfile" "$server" "$work/usr/bin/newsboat"
)
```

The test starts `gleanleaf serve` on `127.0.0.1` only. Both programs share an
isolated temporary `HOME` with a test password, empty database and fresh
Newsboat configuration. The script stops the server and cleans up test data.
Downloaded packages and extracted files remain in a separate temporary directory.

## Read the result

1. The native API imports two synthetic newsletters. Newsboat runs `reload`
   and `print-unread` and should report two unread.
2. The test drives Newsboat in a pseudoterminal, opens `電子報` and one article,
   and identifies its issue number from the body. Back in the article list,
   it checks `/api/v1/articles`. Only that issue should be read.
3. Newsboat syncs again with an empty cache and should report one unread.
   Only then does the script print `PASS`.

If step two fails, check [Google Reader](compatibility.md#google-reader)
`edit-tag`. Newsboat 2.38.0 adds `read` and removes `kept-unread` in one
request. A server accepting only `tracking-kept-unread` returns HTTP 400
and leaves the issue unread.

On Ubuntu 26.04 amd64 with Newsboat 2.38.0 (`newsboat 2.38-0.1` and
`libstfl0 0.22-6`), commit [`b0e88e5`](https://github.com/progamesigner/gleanleaf/commit/b0e88e54fbac3acc5a1c58fba1d80a236e32c148) served both articles but missed the
read update. Commit [`cce469a`](https://github.com/progamesigner/gleanleaf/commit/cce469a5200516bb21bea39427e6d74155a90ce1) with fix [`93988fb`](https://github.com/progamesigner/gleanleaf/commit/93988fbb09552b25b1f4c02ee18d8ca6b9b071b2) passed twice in succession.
This covered Google Reader newsletter sync and read updates only. Fever and
stars were outside the test.
