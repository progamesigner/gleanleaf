"""Run with uv run --with playwright python browser/check.py [--real] after installing Chromium."""

import argparse
import secrets
import sys
from contextlib import contextmanager
from pathlib import Path
from tempfile import TemporaryDirectory
from threading import Thread
from types import SimpleNamespace
from urllib.parse import parse_qs, urlparse

from playwright.sync_api import expect, sync_playwright

ROOT = Path(__file__).resolve().parents[1]
STATIC = ROOT / "static"
STAMP = "2026-12-29T08:25:00Z"
TITLES = [
    "沿著舊水路，走一段臺北的冬天",
    "山城的活字印刷所，還有人在撿字",
    "從鉛筆到鋼筆，我的田野筆記",
    "修一張椅子要花多久？",
    "週末展覽手記：海岸線的另一面",
    "野地裡的臺灣欒樹",
]
COPY = """早上七點，我在巷口買了一個飯糰。雨剛停，騎樓下的地磚還是濕的。沿著市場旁邊的小路走，耳邊忽然多了一點流水聲。

我停下腳步，從兩棟房子之間往裡看。水從石縫裡流過來，繞過一排蕨類，又鑽進了馬路底下。

回家翻開舊地圖，才發現每天經過的那段彎路，恰好沿著百年前的水圳。隔天我又去了一趟，這次帶了筆和紙。

沿途有幾座小橋，窄得只夠一個人走過去。橋的另一端就是人家的門口，一盆薄荷擱在石階上。"""


def article(i):
    return dict(id=i + 1, uid=str(i), feed_id=i % 6 + 1, title=TITLES[i % 6],
                content=COPY if i == 0 else "記下這一季在街角、書店與山林裡的見聞。" * 12,
                url="https://example.org/story", published=STAMP, read=False)


class Mock:
    def __init__(self):
        names = ["島嶼散步", "字裡行間", "寫字的人", "木工日誌", "展覽消息", "自然觀察誌"]
        self.feeds = [dict(id=i+1, title=name, folder="日常/散文" if i < 3 else "藝文" if i < 5 else "",
                           kind="rss", error="", unread=9, last_checked=STAMP, last_success=STAMP)
                      for i, name in enumerate(names)]
        self.rows = [article(i) for i in range(54)]
        self.refresh = None

    def route(self, route):
        request = route.request
        url = urlparse(request.url)
        assert url.hostname == "reader.test"
        path = url.path
        if path == "/" or path.startswith("/static/"):
            route.fulfill(path=STATIC / ("index.html" if path == "/" else Path(path).name))
            return
        if request.method != "GET":
            assert request.headers["x-reader"] == "1"
        if path == "/api/feeds":
            route.fulfill(json=self.feeds)
        elif path == "/api/articles":
            query = parse_qs(url.query)
            rows = [row for row in self.rows if not ("unread" in query and row["read"])]
            offset = int(query["offset"][0])
            route.fulfill(json=rows[offset:offset+50])
        elif path.startswith("/api/articles/"):
            item = self.rows[int(path.split("/")[-1])-1]
            item.update(request.post_data_json)
            route.fulfill(json={"id": item["id"]})
        elif path == "/api/refresh":
            self.refresh = route
        else:
            raise AssertionError(path)


def snapshot(page, name):
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    if args.screens:
        args.screens.mkdir(exist_ok=True, parents=True)
        page.evaluate("document.fonts.ready")
        page.screenshot(path=args.screens / (name + ".png"))


def mocked(page, mobile):
    mock = Mock()
    page.route("**/*", mock.route)
    page.goto("http://reader.test/")
    expect(page.locator(".entry")).to_have_count(50)
    snapshot(page, "mobile-list" if mobile else "desktop")
    with page.expect_request("**/api/refresh"):
        page.click("#refresh")
    page.click("#a2")
    expect(page.locator("#mark")).to_have_text("標為未讀")
    page.locator("#paper").evaluate("el => el.scrollTop = 90")
    top = page.locator("#paper").evaluate("el => el.scrollTop")
    mock.refresh.fulfill(json={"failed": 1, "added": 3, "checked": 6})
    expect(page.locator("#refresh")).to_be_enabled()
    expect(page.locator("article h2")).to_have_text(TITLES[1])
    expect(page.locator("article")).to_be_visible()
    assert page.locator("#paper").evaluate("el => el.scrollTop") == top
    expect(page.locator("#notice")).to_contain_text("3")
    expect(page.locator("#notice")).to_contain_text("1")
    page.keyboard.press("k")
    expect(page.locator("#mark")).to_have_text("標為未讀")
    page.keyboard.press("m")
    expect(page.locator("#mark")).to_have_text("標為已讀")
    page.click("#type")
    page.select_option("[name=theme]", "dark")
    page.keyboard.press("Escape")
    page.reload()
    expect(page.locator("html")).to_have_attribute("data-theme", "dark")
    page.click("#a1")
    expect(page.locator("#mark")).to_have_text("標為未讀")
    snapshot(page, "mobile-dark" if mobile else "desktop-dark")
    page.keyboard.press("u")
    expect(page.locator("#a3")).to_be_visible()
    page.click("#a3")
    expect(page.locator("#mark")).to_have_text("標為未讀")
    if mobile:
        page.click("#back")
    page.click("#more")
    expect(page.locator("#a54")).to_have_count(1)


@contextmanager
def server():
    sys.path.insert(0, str(args.core))
    from app import create_app
    import sources
    from werkzeug.serving import make_server

    def fetch(url, kind, selector):
        if "fail" in url:
            raise ValueError("來源無法連線")
        return [article(0)]

    with TemporaryDirectory() as tmp:
        password = secrets.token_hex()
        app = create_app(dict(DATABASE=str(Path(tmp) / "test.db"), RSS_PASSWORD=password,
                              SOURCES=SimpleNamespace(fetch=fetch, validate_url=sources.validate_url,
                                                      parse_email=sources.parse_email)))
        app.static_folder = str(STATIC)
        http = make_server("127.0.0.1", 0, app)
        thread = Thread(target=http.serve_forever)
        thread.start()
        try:
            yield f"http://127.0.0.1:{http.server_port}/", dict(username="reader", password=password)
        finally:
            http.shutdown()
            thread.join()
            http.server_close()


def real(page, mobile, url):
    page.goto(url)
    expect(page.locator("#items .empty")).to_contain_text("尚未訂閱任何來源")
    snapshot(page, "empty-mobile" if mobile else "empty")
    page.click("#mobileAdd" if mobile else "#add")
    page.fill("[name=title]", "散步")
    page.fill("[name=url]", "https://example.org/story")
    page.fill("[name=folder]", "日常/旅行")
    page.select_option("[name=kind]", "web")
    page.fill("[name=selector]", "article")
    page.click("form .primary")
    expect(page.locator("h1")).to_have_text("散步")
    page.click("#refresh")
    page.click(".entry")
    expect(page.locator("#mark")).to_have_text("標為未讀")
    page.reload()
    expect(page.locator(".entry")).to_have_count(1)
    expect(page.locator(".entry.unseen")).to_have_count(0)
    if mobile:
        page.click("#menu")
    page.locator("nav button", has_text="日常").click()
    expect(page.locator(".entry")).to_have_count(1)
    if mobile:
        page.click("#menu")
    page.locator("nav button", has_text="散步").click()
    page.click("#edit")
    page.fill("[name=interval]", "15")
    page.fill("[name=url]", "https://example.org/fail")
    page.click("form .primary")
    expect(page.locator("#status")).to_contain_text("尚未檢查")
    page.click("#refresh")
    expect(page.locator("#status")).to_contain_text("來源無法連線")
    if mobile:
        page.click("#menu")
    page.click("#settings")
    outlines = ''.join(f'<outline text="報刊{i}" type="rss" xmlUrl="https://example.org/{i}"/>' for i in range(50))
    xml = f'<opml version="2.0"><body><outline text="報刊">{outlines}</outline></body></opml>'
    for i in range(2):
        page.set_input_files("[type=file]", dict(name="feeds.opml", mimeType="application/xml", buffer=xml.encode()))
        page.click("form .primary")
        expect(page.locator("#panel")).to_contain_text("重複 51" if i else "新增 50")
        page.click("#close")
        if mobile:
            page.click("#menu")
        page.click("#settings")
        if not i:
            with page.expect_download() as download:
                page.click("#export")
            xml = download.value.path().read_text()
            assert "報刊" in xml
    page.set_input_files("[type=file]", dict(name="test.eml", mimeType="message/rfc822",
                                            buffer=b"From: test@example.org\r\nSubject: Letter\r\n\r\nHello"))
    page.click("form .primary")
    expect(page.locator("#heading")).to_have_text("匯入結果")
    page.click("#close")
    page.locator(".entry", has_text="Letter").click()
    expect(page.locator("#mark")).to_have_text("標為未讀")
    page.click("#remove")
    expect(page.locator("#heading")).to_contain_text("刪除")
    page.keyboard.press("Escape")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--real", action="store_true")
    parser.add_argument("--core", type=Path, default=ROOT)
    parser.add_argument("--screens", type=Path)
    args = parser.parse_args()
    expect.set_options(timeout=15000)
    with sync_playwright() as driver:
        browser = driver.chromium.launch()
        for mobile in (False, True):
            options = dict(viewport=dict(width=390 if mobile else 1440, height=844 if mobile else 960),
                           is_mobile=mobile, has_touch=mobile, locale="zh-TW")
            errors = []
            if args.real:
                with server() as (url, auth):
                    page = browser.new_page(http_credentials=auth, **options)
                    page.on("pageerror", lambda e: errors.append(str(e)))
                    page.set_default_timeout(15000)
                    real(page, mobile, url)
            else:
                page = browser.new_page(**options)
                page.on("pageerror", lambda e: errors.append(str(e)))
                page.set_default_timeout(15000)
                mocked(page, mobile)
            assert not errors, errors
            page.close()
            print("mobile" if mobile else "desktop", "passed")
        browser.close()
