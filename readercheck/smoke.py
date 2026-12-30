"""Run a local Gleanleaf server and exercise it with Newsboat."""

import base64
import http.client
import json
import os
from pathlib import Path
import pty
import re
import select
import socket
import subprocess
import sys
import tempfile
import time


def open_article(reader, home, env, api):
    master, slave = pty.openpty()

    def expect(marker):
        output = b""
        deadline = time.monotonic() + 30
        while not (match := re.search(marker, output)):
            if ui.poll() is not None or time.monotonic() >= deadline:
                raise RuntimeError(f"Newsboat did not display {marker!r}: {output[-300:]!r}")
            if select.select([master], [], [], 0.2)[0]:
                output += os.read(master, 8192)
        return match

    with os.fdopen(master, "rb"), os.fdopen(slave, "rb"), subprocess.Popen(
        [reader], cwd=home, env=env, stdin=slave, stdout=slave, stderr=slave
    ) as ui:
        try:
            expect("電子報".encode())
            os.write(master, b"\r")
            expect(b"Issue [12]")
            os.write(master, b"\r")
            n = expect(rb"Synthetic content ([12])")[1].decode()
            os.write(master, b"q")
            for _ in range(50):
                articles = api("articles")
                if len(articles) == 2 and all(
                    a["read"] == (a["title"] == f"Issue {n}") for a in articles
                ):
                    break
                time.sleep(0.1)
            else:
                raise RuntimeError("Newsboat opened an article but read state did not sync")
            os.write(master, b"qq")
            if ui.wait(timeout=10):
                raise RuntimeError("Newsboat exited with an error")
        finally:
            if ui.poll() is None:
                ui.kill()


def main(server, reader, home):
    env = {"HOME": str(home), "LANG": "C.UTF-8", "TERM": "xterm"}
    if "LD_LIBRARY_PATH" in os.environ:
        env["LD_LIBRARY_PATH"] = os.environ["LD_LIBRARY_PATH"]
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        addr = "127.0.0.1:%d" % sock.getsockname()[1]
    password = "dummy-newsboat-test"
    auth = base64.b64encode(f"reader:{password}".encode()).decode()

    def api(path, body=None):
        conn = http.client.HTTPConnection(addr, timeout=3)
        headers = {"Authorization": f"Basic {auth}", "X-Reader": "1"}
        if body:
            headers["Content-Type"] = "multipart/form-data; boundary=check"
        conn.request("POST" if body else "GET", "/api/v1/" + path, body, headers)
        response = conn.getresponse()
        data = response.read()
        conn.close()
        if response.status != 200:
            raise RuntimeError((response.status, data))
        return json.loads(data)

    config = home / ".newsboat"
    config.mkdir()
    (config / "config").write_text(f"""urls-source freshrss
freshrss-url "http://{addr}"
freshrss-login reader
freshrss-password "{password}"
freshrss-show-special-feeds no
""")
    with subprocess.Popen([server, "serve"], cwd=home, env=dict(
        env, GLEANLEAF_ADDR=addr, GLEANLEAF_PASSWORD=password,
        GLEANLEAF_DB=str(home / "test.sqlite3"),
    )) as process:
        try:
            for _ in range(600):
                if process.poll() is not None:
                    raise RuntimeError("Gleanleaf exited")
                try:
                    if api("articles"):
                        raise RuntimeError("Expected an empty database")
                    break
                except ConnectionRefusedError:
                    time.sleep(0.05)
            else:
                raise TimeoutError("Gleanleaf did not start")

            for n in (1, 2):
                api("newsletter", (
                    '--check\r\nContent-Disposition: form-data; name="file"; filename="test.eml"\r\n'
                    'Content-Type: message/rfc822\r\n\r\n'
                    f'From: sender@example.invalid\r\nMessage-ID: <{n}@example.invalid>\r\n'
                    f'Subject: Issue {n}\r\n\r\nSynthetic content {n}\r\n--check--\r\n'
                ).encode())

            def reload(unread, *args):
                result = subprocess.run(
                    [reader, *args, "-x", "reload", "print-unread"], cwd=home, env=env,
                    check=True, timeout=120, stdout=subprocess.PIPE, text=True,
                )
                print(result.stdout.strip(), flush=True)
                if result.stdout.split()[:1] != [str(unread)]:
                    raise RuntimeError(f"Expected {unread} unread articles")

            reload(2)
            open_article(reader, home, env, api)
            reload(1, "-c", home / "fresh.db")
            print("PASS: Newsboat FreshRSS sync and read status")
        finally:
            process.terminate()


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit("usage: python3 readercheck/smoke.py /path/to/gleanleaf /path/to/newsboat")
    with tempfile.TemporaryDirectory(prefix="gleanleaf-newsboat-") as tmp:
        main(Path(sys.argv[1]).resolve(), Path(sys.argv[2]).resolve(), Path(tmp))
