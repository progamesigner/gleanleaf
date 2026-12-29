import threading
import time
from concurrent.futures import ThreadPoolExecutor
from urllib.parse import urlsplit

import pytest

from reader import add_feed, database, initialize, refresh


class TimedSources:
    def __init__(self):
        self.lock = threading.Lock()
        self.active = set()
        self.peak = 0
        self.overlap = False
        self.started = threading.Event()
        self.release = threading.Event()
        self.release.set()

    def fetch(self, url, kind, selector):
        host = urlsplit(url).hostname
        with self.lock:
            if host in self.active:
                self.overlap = True
            self.active.add(host)
            self.peak = max(self.peak, len(self.active))
            self.started.set()
        self.release.wait(5)
        time.sleep(0.03)
        with self.lock:
            self.active.remove(host)
        return []


def test_bounded_refresh(tmp_path):
    path = tmp_path / "test.db"
    initialize(path)
    with database(path) as db:
        for i in range(150):
            add_feed(db, ("title", f"https://site{i // 10}.test/{i}", "rss", "", "", 60))
    sources = TimedSources()
    start = time.monotonic()
    result = refresh(path, sources)
    print(f"150 feeds at 30ms: {time.monotonic() - start:.3f}s, peak {sources.peak}")
    assert result["checked"] == 150 and result["failed"] == 0
    assert 2 <= sources.peak <= 5 and not sources.overlap


def test_no_queue(tmp_path):
    path = tmp_path / "test.db"
    initialize(path)
    with database(path) as db:
        add_feed(db, ("title", "https://example.test", "rss", "", "", 60))
    sources = TimedSources()
    sources.release.clear()
    with ThreadPoolExecutor(1) as pool:
        running = pool.submit(refresh, path, sources)
        assert sources.started.wait(5)
        with pytest.raises(BlockingIOError):
            refresh(path, sources)
        sources.release.set()
        assert running.result()["checked"] == 1


@pytest.mark.parametrize(("count", "size", "expected"), [(150, 1, 10), (3, 1024 * 1024, 2)])
def test_refresh_commits_by_count_or_size(tmp_path, monkeypatch, count, size, expected):
    import sqlite3

    path = tmp_path / "batch.db"
    initialize(path)
    with database(path) as db:
        for i in range(count):
            add_feed(db, ("title", f"https://example.test/{i}", "rss", "", "", 60))
    connect = sqlite3.connect
    commits = []

    def trace_connect(*args, **kwargs):
        db = connect(*args, **kwargs)
        db.set_trace_callback(lambda sql: commits.append(sql) if sql == "COMMIT" else None)
        return db

    monkeypatch.setattr(sqlite3, "connect", trace_connect)

    class Fixture:
        @staticmethod
        def fetch(url, kind, selector):
            return [dict(uid="id", title="t", content="x" * size, url=url, published="", id=1, read=False)]

    assert refresh(path, Fixture)["added"] == count
    assert len(commits) == expected


def test_flush_before_slow_download_ends(tmp_path):
    path = tmp_path / "slow.db"
    initialize(path)
    with database(path) as db:
        for i in range(2):
            add_feed(db, ("title", f"https://example.test/{i}", "rss", "", "", 60))
    waiting, release = threading.Event(), threading.Event()

    class Fixture:
        @staticmethod
        def fetch(url, kind, selector):
            if url.endswith("/1"):
                waiting.set()
                release.wait(10)
            return [dict(uid="id", title="t", content="x", url=url, published="")]

    with ThreadPoolExecutor(1) as pool:
        future = pool.submit(refresh, path, Fixture)
        try:
            assert waiting.wait(5)
            with database(path) as db:
                db.execute("PRAGMA busy_timeout=500")
                with db:
                    db.execute("UPDATE feeds SET title='changed' WHERE id=1")
                deadline = time.monotonic() + 5
                while not db.execute("SELECT 1 FROM articles").fetchone():
                    assert time.monotonic() < deadline
                    time.sleep(0.05)
                assert not future.done()
        finally:
            release.set()
        assert future.result()["added"] == 2
