"""Exercise a Gleanleaf executable through HTTP only."""

import argparse
import base64
import hashlib
import json
import secrets
import socket
import subprocess
import time
from contextlib import contextmanager
from http.client import HTTPConnection
from pathlib import Path
from tempfile import TemporaryDirectory
from urllib.parse import urlencode

OPML = """<opml version="2.0"><body>
<outline text="研究"><outline text="A &amp; B">
<outline type="newsletter" text="拾頁週報" interval="120"/>
</outline></outline></body></opml>""".encode()
STATE = "user/-/state/com.google/"
READER = "/reader/api/0/"
NATIVE = "/api/v1/"


def check(label, actual, expected):
    if actual != expected:
        raise AssertionError(f"{label}: got {actual!r}, expected {expected!r}")


class Client:
    def __init__(self, port, password):
        self.port = port
        login = f"reader:{password}".encode()
        self.basic = "Basic " + base64.b64encode(login).decode()
        self.key = hashlib.md5(login, usedforsecurity=False).hexdigest()

    def request(self, path, auth="", form=None, body=None, mime="", method="GET"):
        headers = {}
        if auth:
            headers["Authorization"] = auth
        if form is not None:
            body = urlencode(form)
            mime = "application/x-www-form-urlencoded"
            method = "POST"
        if body is not None:
            headers["Content-Type"] = mime
            if path.startswith(NATIVE):
                headers["X-Reader"] = "1"
        conn = HTTPConnection("127.0.0.1", self.port, timeout=5)
        try:
            conn.request(method, path, body, headers)
            response = conn.getresponse()
            data = response.read()
            if not 200 <= response.status < 300:
                raise AssertionError(f"{method} {path}: HTTP {response.status}")
            return data
        finally:
            conn.close()

    def native(self, path):
        return json.loads(self.request(NATIVE + path, self.basic))

    def upload(self, path, filename, data):
        body = (f'--fixture\r\nContent-Disposition: form-data; name="file"; '
                f'filename="{filename}"\r\n\r\n').encode() + data + b"\r\n--fixture--\r\n"
        return json.loads(self.request(NATIVE + path, self.basic, body=body, method="POST",
                                       mime="multipart/form-data; boundary=fixture"))

    def login(self, password):
        lines = self.request("/accounts/ClientLogin", form={
            "Email": "reader", "Passwd": password, "service": "reader"
        }).decode().splitlines()
        token = next(line[5:] for line in lines if line.startswith("Auth="))
        self.google = "GoogleLogin auth=" + token

    def reader(self, path):
        return json.loads(self.request(READER + path, self.google))

    def fever(self, query="", **fields):
        result = json.loads(self.request("/fever/?api" + query, form={
            "api_key": self.key, **fields
        }))
        check("Fever auth", result["auth"], 1)
        return result


@contextmanager
def server(binary, home, password):
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    client = Client(port, password)
    env = dict(HOME=home, GLEANLEAF_ADDR=f"127.0.0.1:{port}",
               GLEANLEAF_DB=str(Path(home) / "fixture.db"), GLEANLEAF_PASSWORD=password)
    with subprocess.Popen([binary, "serve"], cwd=home, env=env) as process:
        try:
            deadline = time.monotonic() + 10
            while process.poll() is None:
                try:
                    client.native("feeds")
                    break
                except ConnectionRefusedError:
                    if time.monotonic() >= deadline:
                        raise
                    time.sleep(0.05)
            else:
                raise RuntimeError(f"serve exited with {process.returncode}")
            client.login(password)
            yield client
        finally:
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    process.kill()
                    raise


def sync(client, cursor, expected):
    latest = {}
    for _ in range(50):
        page = client.native(f"sync?cursor={cursor}&limit=1")
        changes = page["changes"]
        if changes:
            change, = changes
            if page["cursor"] <= cursor:
                raise AssertionError("sync cursor stalled")
            key = change["entity"], change["id"]
            check(f"sync {key} deleted", change["deleted"], False)
            latest[key] = change["value"]
        else:
            check("empty page", page["more"], False)
        cursor = page["cursor"]
        if not page["more"]:
            for key, value in expected.items():
                check(f"sync {key}", latest.get(key), value)
            check("sync replay", client.native(f"sync?cursor={cursor}&limit=1")["changes"], [])
            return cursor
    raise AssertionError("sync did not finish")


def verify(client, read, starred):
    feed, = client.native("feeds")
    check("subscription", (feed["title"], feed["folder"], feed["kind"], feed["interval"],
                           feed["unread"]), ("拾頁週報", "研究/A & B", "newsletter", 120, 2 - read))
    articles = client.native("articles")
    check("native titles", [a["title"] for a in articles], ["Target", "Control"])
    subs = client.reader("subscription/list?output=json")["subscriptions"]
    check("Google subscriptions", [s["title"] for s in subs], [feed["title"]])
    feeds = client.fever("&feeds")["feeds"]
    check("Fever feeds", [f["title"] for f in feeds], [feed["title"]])
    google = client.reader("stream/contents/user/-/state/com.google/reading-list?output=json")["items"]
    fever = client.fever("&items")["items"]
    for name, rows in (("Google", google), ("Fever", fever)):
        check(name, sorted(row["title"] for row in rows), ["Control", "Target"])
        check(name + " distinct IDs", len({row["id"] for row in rows}), 2)
    google = {row["title"]: row for row in google}
    fever = {row["title"]: row for row in fever}
    for article in articles:
        title = article["title"]
        g = google[title]
        f = fever[title]
        flags = (read, starred) if title == "Target" else (False, False)
        check("native feed", article["feed_id"], feed["id"])
        check("Google feed", g["origin"]["streamId"], subs[0]["id"])
        check("Fever feed", f["feed_id"], feeds[0]["id"])
        check("native flags", (article["read"], article["starred"]), flags)
        check("Google flags", tuple(STATE + tag in g["categories"] for tag in ("read", "starred")), flags)
        check("Fever flags", (f["is_read"], f["is_saved"]), flags)
        for content in (article["content"], g["summary"]["content"], f["html"]):
            if f"Body of {title}" not in content:
                raise AssertionError(f"wrong content for {title}: {content!r}")
    return feed, articles, google["Target"]["id"], fever["Target"]["id"]


def run(binary):
    password = secrets.token_hex(24)
    with TemporaryDirectory() as home:
        with server(binary, home, password) as client:
            check("empty database", client.native("feeds"), [])
            check("import", client.upload("import", "feeds.opml", OPML)["added"], 1)
            for title in ("Control", "Target"):
                data = (f"From: test@example.invalid\r\nMessage-ID: <{title}@example.invalid>\r\n"
                        f"Subject: {title}\r\n\r\nBody of {title}\r\n").encode()
                client.upload("newsletter", "test.eml", data)
            feed, articles, gid, fid = verify(client, False, False)
            target = articles[0]["id"]
            expected = {("article", a["id"]): a for a in articles}
            expected["feed", feed["id"]] = feed
            cursor = sync(client, 0, expected)
            print("PASS OPML + EML → native, Google Reader, Fever and paginated sync")

            token = client.request(READER + "token", client.google).decode().strip()
            client.request(READER + "edit-tag", client.google,
                           form={"T": token, "i": gid, "a": STATE + "read"})
            feed, articles, _, _ = verify(client, True, False)
            cursor = sync(client, cursor, {("article", target): articles[0]})
            client.fever(mark="item", **{"as": "saved"}, id=fid)
            saved = verify(client, True, True)
            print("PASS Google read → Fever save → native")

        with server(binary, home, password) as client:
            check("restart", verify(client, True, True), saved)
            cursor = sync(client, cursor, {("article", target): saved[1][0]})
            client.request(NATIVE + f"articles/{target}", client.basic, method="PATCH",
                           mime="application/json", body=b'{"read":false,"starred":false}')
            _, articles, _, _ = verify(client, False, False)
            sync(client, cursor, {("article", target): articles[0]})
            exported = client.request(NATIVE + "export", client.basic)
            print("PASS restart, resumed sync and native reset → Google Reader and Fever")

    with TemporaryDirectory() as home, server(binary, home, password) as client:
        check("restore", client.upload("import", "export.opml", exported)["added"], 1)
        restored, = client.native("feeds")
        for key in ("title", "folder", "interval", "kind"):
            check(key, restored[key], feed[key])
        check("articles excluded from OPML", client.native("articles"), [])
        check("restored unread", restored["unread"], 0)
        print("PASS OPML round trip into independent database")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    run(parser.parse_args().binary.resolve(strict=True))
