import sqlite3
from collections import defaultdict, deque
from concurrent.futures import FIRST_COMPLETED, ThreadPoolExecutor, wait
from contextlib import contextmanager
from datetime import UTC, datetime, timedelta
from pathlib import Path
from threading import Lock
from time import monotonic
from urllib.parse import urlsplit

FIELDS = ("title", "url", "kind", "selector", "folder", "interval")
refresh_lock = Lock()


@contextmanager
def database(path):
    db = sqlite3.connect(path, timeout=15)
    db.row_factory = sqlite3.Row
    try:
        db.execute("PRAGMA foreign_keys=ON")
        db.execute("PRAGMA synchronous=FULL")
        with db:
            yield db
    finally:
        db.close()


def initialize(path):
    Path(path).parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    with database(path) as db:
        db.execute("PRAGMA journal_mode=WAL")
        db.executescript("""
            BEGIN;
            CREATE TABLE IF NOT EXISTS feeds (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                title TEXT NOT NULL, url TEXT NOT NULL, kind TEXT NOT NULL,
                selector TEXT NOT NULL, folder TEXT NOT NULL, interval INTEGER NOT NULL,
                last_checked TEXT NOT NULL DEFAULT '', last_success TEXT NOT NULL DEFAULT '',
                error TEXT NOT NULL DEFAULT '', UNIQUE(kind,url,selector)
            );
            CREATE TABLE IF NOT EXISTS articles (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                feed_id INTEGER NOT NULL REFERENCES feeds ON DELETE CASCADE,
                uid TEXT NOT NULL, title TEXT NOT NULL, url TEXT NOT NULL,
                content TEXT NOT NULL, published TEXT NOT NULL,
                read INTEGER NOT NULL DEFAULT 0, UNIQUE(feed_id,uid)
            );
            CREATE INDEX IF NOT EXISTS unread ON articles(feed_id,read);
            CREATE TABLE IF NOT EXISTS empty_folders (path TEXT PRIMARY KEY);
            PRAGMA user_version=1;
            COMMIT;
        """)


def clean_text(value):
    if not isinstance(value, str) or len(value) > 4096:
        raise ValueError("文字欄位格式或長度有誤")
    if any(ord(c) < 32 or 0xd800 <= ord(c) <= 0xdfff or c in "\ufffe\uffff" for c in value):
        raise ValueError("文字含有無效字元")
    return value.strip()


def folder_path(value):
    path = clean_text(value)
    parts = [p.strip() for p in path.split("/")]
    if path and (len(parts) > 64 or not all(parts)):
        raise ValueError("資料夾路徑有誤")
    return "/".join(parts)


def settings(data, sources):
    if data.keys() - set(FIELDS):
        raise ValueError("訂閱欄位有誤")
    kind = data.get("kind", "rss")
    if kind not in ("rss", "web", "newsletter"):
        raise ValueError("不支援這種訂閱來源")
    url = clean_text(data.get("url", ""))
    selector = clean_text(data.get("selector", ""))
    if kind != "web" and selector:
        raise ValueError("只有網頁可指定選擇器")
    if kind == "newsletter":
        if url:
            raise ValueError("電子報不需要網址")
    else:
        url = sources.validate_url(url)
    title = clean_text(data.get("title", "")) or url or "電子報"
    minutes = data.get("interval", 60)
    if type(minutes) is not int or not 5 <= minutes <= 525600:
        raise ValueError("更新間隔須為 5 至 525600 分鐘的整數")
    return title, url, kind, selector, folder_path(data.get("folder", "")), minutes


def add_feed(db, values):
    return db.execute("""
        INSERT INTO feeds(title,url,kind,selector,folder,interval) VALUES (?,?,?,?,?,?)
    """, values).lastrowid


def store_article(db, feed_id, item, web=False):
    uid = item["uid"]
    if web:
        previous = db.execute(
            "SELECT id,uid FROM articles WHERE feed_id=? ORDER BY id DESC LIMIT 1", (feed_id,)
        ).fetchone()
        if previous and previous["uid"].partition(":")[2] == uid:
            return 0
        uid = f"{previous['id'] if previous else 0}:{uid}"
    return db.execute("""
        INSERT INTO articles(feed_id,uid,title,url,content,published) VALUES (?,?,?,?,?,?)
        ON CONFLICT(feed_id,uid) DO NOTHING
    """, (feed_id, uid, item["title"], item["url"], item["content"], item["published"])).rowcount


def fetch_one(sources, feed):
    try:
        return sources.fetch(feed["url"], feed["kind"], feed["selector"]), ""
    except ValueError as exc:
        return [], str(exc) or "更新失敗"
    except Exception:
        return [], "更新失敗"


def fetch_batches(pool, sources, feeds, scheduled):
    groups = defaultdict(deque)
    now = datetime.now(UTC)
    for feed in feeds:
        if scheduled and feed["last_checked"]:
            due = datetime.fromisoformat(feed["last_checked"]) + timedelta(minutes=feed["interval"])
            if due > now:
                continue
        host = urlsplit(feed["url"]).hostname.rstrip(".").lower()
        groups[host].append(feed)
    ready = deque(groups)
    pending = {}
    batch = []
    size = 0
    deadline = None
    while ready or pending:
        while ready and len(pending) < 5:
            host = ready.popleft()
            feed = groups[host].popleft()
            pending[pool.submit(fetch_one, sources, feed)] = host, feed
        timeout = None if deadline is None else max(0, deadline - monotonic())
        done, _ = wait(pending, timeout=timeout, return_when=FIRST_COMPLETED)
        if not done:
            yield batch
            batch, size, deadline = [], 0, None
        while done:
            task = done.pop()
            host, feed = pending.pop(task)
            items, error = task.result()
            if deadline is None:
                deadline = monotonic() + 2
            batch.append((feed, items, error, datetime.now(UTC).isoformat()))
            size += sum(
                len(article[key].encode()) for article in items
                for key in ("uid", "title", "url", "content", "published")
            )
            if len(batch) >= 15 or size >= 2 * 1024 * 1024 or monotonic() >= deadline:
                yield batch
                batch, size, deadline = [], 0, None
            if groups[host]:
                ready.append(host)
            del task, items
    if batch:
        yield batch


def refresh(path, sources, feed_id=None, scheduled=False):
    if not refresh_lock.acquire(blocking=False):
        if scheduled:
            return
        raise BlockingIOError
    try:
        with database(path) as db, ThreadPoolExecutor(max_workers=5) as pool:
            if feed_id is not None and not db.execute(
                "SELECT 1 FROM feeds WHERE id=?", (feed_id,)
            ).fetchone():
                raise LookupError
            feeds = db.execute("""
                SELECT * FROM feeds WHERE kind!='newsletter' AND (? IS NULL OR id=?)
            """, (feed_id, feed_id)).fetchall()
            totals = dict(added=0, failed=0, checked=0)
            for batch in fetch_batches(pool, sources, feeds, scheduled):
                with db:
                    for feed, items, error, now in batch:
                        save_result(db, feed, items, error, now, totals)
                del batch
            return totals
    finally:
        refresh_lock.release()


def save_result(db, feed, items, error, now, totals):
    # A subscription may have changed while the request was in flight.
    updated = db.execute("""
        UPDATE feeds SET last_checked=?, error=?,
            last_success=CASE WHEN ?='' THEN ? ELSE last_success END
        WHERE id=? AND url=? AND kind=? AND selector=?
    """, (now, error, error, now, feed["id"], feed["url"], feed["kind"], feed["selector"]))
    if not updated.rowcount:
        return
    totals["checked"] += 1
    if error:
        totals["failed"] += 1
        return
    for item in reversed(items):
        totals["added"] += store_article(db, feed["id"], item, feed["kind"] == "web")
