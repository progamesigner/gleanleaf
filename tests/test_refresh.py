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
