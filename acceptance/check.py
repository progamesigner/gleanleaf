"""在暫存資料庫驗收拾頁。從專案根目錄執行 python -m acceptance.check。"""

import os
from io import BytesIO
from pathlib import Path
from tempfile import TemporaryDirectory
from time import perf_counter
from unittest.mock import patch

BASE = "https://gleanleaf.invalid"
WEB = f"{BASE}/page"
BODY = "拾頁離線測試文章。" * 40


def rss(url):
    items = "".join(
        f"<item><title>文章 {i}</title><link>{url}/{i}</link>"
        f"<description>{BODY}</description></item>" for i in range(20)
    )
    return f'<rss version="2.0"><channel><title>拾頁</title>{items}</channel></rss>'.encode()


def check(db):
    import app
    import sources

    pages = {f"{BASE}/{i}": rss(f"{BASE}/{i}") for i in range(150)}
    requests = []

    async def download(url):
        requests.append(url)
        return url, pages[url], "utf-8"

    def api(method, path, **kwargs):
        response = client.open("/api/" + path, method=method, auth=("reader", os.environ["RSS_PASSWORD"]),
                               headers={"X-Reader": "1"}, **kwargs)
        assert 200 <= response.status_code < 300, (method, path, response.status, response.json)
        return response.json

    def articles(query=""):
        rows = []
        while True:
            batch = api("GET", f"articles?{query}&offset={len(rows)}&limit=50")
            rows.extend(batch)
            if len(batch) < 50:
                return rows

    with patch.object(sources, "_download", download):
        client = app.create_app().test_client()
        outlines = "".join(f'<outline text="{url}" type="rss" xmlUrl="{url}"/>' for url in pages)
        opml = f'<opml version="2.0"><head><title>拾頁</title></head><body>{outlines}</body></opml>'
        result = api("POST", "import", data={"file": (BytesIO(opml.encode()), "feeds.opml")})
        assert result == {"added": 150, "duplicates": 0, "failed": 0}, result
        feeds = api("GET", "feeds")
        assert sorted(f["url"] for f in feeds) == sorted(pages)
        assert all(f["kind"] == "rss" for f in feeds)
        expected = {f"{f['url']}/{i}": f["id"] for f in feeds for i in range(20)}
        print("OPML 一次匯入 150 個 RSS 來源，無重複或失敗")

        marked = set()
        for label in ("首次", "重複"):
            requests.clear()
            start = perf_counter()
            result = api("POST", "refresh", json={})
            elapsed = perf_counter() - start
            size = db.stat().st_size
            assert sorted(requests) == sorted(pages), result
            feeds = api("GET", "feeds")
            assert len(feeds) == 150 and all(f["last_success"] and not f["error"] for f in feeds), result
            rows = articles()
            assert len(rows) == 3000 and {r["url"]: r["feed_id"] for r in rows} == expected
            assert all(r["content"] == BODY and r["read"] is (r["id"] in marked) for r in rows)
            unread = [r for r in rows if not r["read"]]
            assert articles("unread=1") == unread
            for feed in feeds:
                assert feed["unread"] == sum(r["feed_id"] == feed["id"] for r in unread)
            print(f"{label}更新 150 × 20，{elapsed:.3f} 秒，DB {size} bytes，未讀 {len(unread)} 篇")
            if not marked:
                marked.add(rows[0]["id"])
                path = f"articles/{rows[0]['id']}"
                api("PATCH", path, json={"read": True})
                client = app.create_app().test_client()
        api("PATCH", path, json={"read": False})
        assert len(articles("unread=1")) == 3000

        key = api("POST", "feeds", json={"kind": "web", "url": WEB, "selector": "main"})["id"]
        for i, (value, history) in enumerate(zip("AABA", ("A", "A", "BA", "ABA"))):
            pages[WEB] = f"<nav>{i}</nav><main>{value}</main>".encode()
            api("POST", "refresh", json={"feed_id": key})
            assert [r["content"] for r in articles(f"feed={key}")] == list(history)
        print("網頁 A → A → B → A，保留 3 筆紀錄")

        mail = b"Subject: Test\r\nMessage-ID: <test@gleanleaf.invalid>\r\n\r\nHello"
        for _ in range(2):
            api("POST", "newsletter", data={"file": (BytesIO(mail), "test.eml")})
        key, = [f["id"] for f in api("GET", "feeds") if f["kind"] == "newsletter"]
        item, = articles(f"feed={key}")
        assert item["content"] == "Hello" and item["read"] is False
        api("DELETE", f"articles/{item['id']}")
        assert not articles(f"feed={key}")
        print("同一封電子報匯入兩次只留 1 篇，刪除後剩 0 篇")


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("請關閉 Python 最佳化模式，才能執行 assert 檢查。")
    with TemporaryDirectory() as directory:
        db = Path(directory) / "check.sqlite3"
        os.environ.update(RSS_DB=str(db), RSS_PASSWORD="offline-test")
        check(db)
