import asyncio
from email.message import EmailMessage

import pytest

import sources

URL = "https://example.org/news"


@pytest.fixture(autouse=True)
def offline(monkeypatch):
    def blocked(*args, **kwargs):
        pytest.fail("unexpected network access")

    monkeypatch.setattr(sources.aiohttp, "ClientSession", blocked)


@pytest.fixture
def read(monkeypatch):
    def run(body, kind="web", selector="", charset=None):
        async def download(url):
            assert url == URL
            return URL, body.encode() if isinstance(body, str) else body, charset

        monkeypatch.setattr(sources, "_download", download)
        return sources.fetch(URL, kind, selector)

    return run


def test_selected_content(read):
    page = """<title>消息</title><nav>clock</nav><main><p>第一則</p>
              <p>新 &amp; 舊<script>private</script></p></main>"""
    (item,) = read(page, selector="main > p")
    assert item == {
        "uid": item["uid"],
        "title": "消息",
        "content": "第一則 新 & 舊",
        "url": URL,
        "published": "",
    }
    assert item["uid"]
    assert read(page.replace("clock", "tick"), selector="main")[0] == item
    assert read(page.replace("新", "更新"), selector="main")[0]["uid"] != item["uid"]
    assert read(page)[0]["content"] == "clock 第一則 新 & 舊"


@pytest.mark.parametrize("selector", ["[", ".missing", "script"])
def test_selector_failure(read, selector):
    with pytest.raises(ValueError):
        read("<p>news</p><script>hidden</script>", selector=selector)


def test_email():
    msg = EmailMessage()
    msg["Subject"] = "每週快報"
    msg["Date"] = "Wed, 01 Jan 2025 08:00:00 +0800"
    msg["Message-ID"] = "<issue@example.org>"
    msg.set_content("plain text")
    msg.add_alternative("<b>html</b>", subtype="html")
    msg.add_attachment("private", filename="secret.txt")
    article = sources.parse_email(msg.as_bytes())
    assert article == {
        "uid": article["uid"],
        "title": "每週快報",
        "url": "",
        "content": "plain text",
        "published": "2025-01-01T00:00:00+00:00",
    }
    msg.replace_header("Subject", "forward")
    assert sources.parse_email(msg.as_bytes())["uid"] == article["uid"]


def test_html_email():
    msg = EmailMessage()
    msg.set_content("<style>a{}</style><p>中文<img src='cid:test'></p>", subtype="html")
    first = sources.parse_email(msg.as_bytes())
    assert first["content"] == "中文"
    assert first["uid"] and first["published"] == ""
    assert first == sources.parse_email(msg.as_bytes())


@pytest.mark.parametrize(
    "raw",
    [
        b"",
        b"not an email",
        b"Subject: empty\n\n",
        b"Content-Type: application/pdf\n\nbinary",
    ],
)
def test_unreadable_email(raw):
    with pytest.raises(ValueError):
        sources.parse_email(raw)


@pytest.mark.parametrize(
    "url",
    [
        "ftp://example.org",
        "https:///news",
        "https://user:pass@example.org",
        "https://example.org:0",
        "https://example.org:65536",
        "https://bad host",
        "http://localhost",
        "http://127.0.0.1",
        "http://127.1",
        "http://2130706433",
        "http://0x7f000001",
        "http://10.0.0.1",
        "http://169.254.169.254",
        "http://100.64.0.1",
        "http://224.0.0.1",
        "http://[::1]",
        "http://[fc00::1]",
        "http://[::ffff:127.0.0.1]",
        "http://[64:ff9b::a00:1]",
        "http://[fe80::1%25eth0]",
        "https://m.facebook.com./news",
        "https://FB.com",
        "https://fb.watch/123",
        "http://example.org\\@evil.org",
        "http://example.org\n",
        None,
    ],
)
def test_rejected_urls(url):
    with pytest.raises(ValueError):
        sources.validate_url(url)


def test_url_without_dns(monkeypatch):
    monkeypatch.setattr(sources.socket, "getaddrinfo", lambda *a: pytest.fail("DNS"))
    assert sources.validate_url(URL + "#fragment") == URL
    assert sources.validate_url("http://8.8.8.8:8080/a") == "http://8.8.8.8:8080/a"
    assert sources.validate_url("https://[2606:4700:4700::1111]/")
    assert sources.validate_url("https://例子.tw/最新")


def test_dns_pinning(monkeypatch):
    answers = [{"host": "1.1.1.1"}]

    async def resolve(self, host, port, family):
        return answers

    monkeypatch.setattr(sources.aiohttp.AsyncResolver, "resolve", resolve)
    resolver = object.__new__(sources._PublicResolver)
    assert asyncio.run(resolver.resolve("example.org", 443)) == answers
    answers.append({"host": "192.168.0.1"})
    with pytest.raises(ValueError):
        asyncio.run(resolver.resolve("example.org", 443))


class Response:
    def __init__(self, status=200, body=b"hello", **headers):
        self.status = status
        self.headers = headers
        self.content = self
        self.charset = None
        self.body = body

    async def iter_chunked(self, size):
        yield self.body
        yield b"!"

    async def __aenter__(self):
        return self

    async def __aexit__(self, *args):
        pass


@pytest.fixture
def http(monkeypatch):
    calls = []
    responses = []

    class Session:
        def __init__(self, **kwargs):
            self.connector = kwargs["connector"]
            assert isinstance(self.connector._resolver, sources._PublicResolver)
            assert kwargs["auto_decompress"] is False

        async def __aenter__(self):
            return self

        async def __aexit__(self, *args):
            await self.connector.close()

        def get(self, url, *, allow_redirects):
            assert not allow_redirects
            calls.append(str(url))
            return responses.pop(0)

    monkeypatch.setattr(sources.aiohttp, "ClientSession", Session)
    return calls, responses


def test_redirect(http):
    calls, responses = http
    responses.extend([Response(301, Location="/next"), Response()])
    assert sources.fetch(URL, "web")[0]["url"] == "https://example.org/next"
    assert calls == [URL, "https://example.org/next"]


@pytest.mark.parametrize(
    "location", ["http://127.0.0.1", "https://facebook.com", "file:///tmp"]
)
def test_redirect_forbidden(http, location):
    calls, responses = http
    responses.append(Response(302, Location=location))
    with pytest.raises(ValueError):
        sources.fetch(URL, "web")
    assert calls == [URL]


@pytest.mark.parametrize(
    "response",
    [
        Response(302),
        Response(404),
        Response(200, **{"Content-Encoding": "gzip"}),
        Response(200, b"12345678"),
    ],
)
def test_download_errors(http, monkeypatch, response):
    monkeypatch.setattr(sources, "_MAX_BYTES", 8)
    http[1].append(response)
    with pytest.raises(ValueError) as exc:
        sources.fetch(URL + "?key=secret", "web")
    assert "secret" not in str(exc.value)


def test_redirect_limit(http):
    calls, responses = http
    responses.extend([Response(307, Location=URL)] * 10)
    with pytest.raises(ValueError):
        sources.fetch(URL, "web")
    assert len(calls) == sources._REDIRECTS + 1


def test_timeout(http, monkeypatch):
    async def stall(self, size):
        await asyncio.sleep(2)
        yield b"late"

    monkeypatch.setattr(Response, "iter_chunked", stall)
    monkeypatch.setattr(sources, "_TIMEOUT", 0.05)
    http[1].append(Response())
    with pytest.raises(ValueError, match="逾時"):
        sources.fetch(URL, "web")


def test_rss(read):
    xml = """<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/">
      <channel><title>Example</title><item>
      <title>快報 &amp; 其他</title><guid isPermaLink="false">abc</guid>
      <link>/item</link><description>short</description>
      <content:encoded><![CDATA[<p>full</p><script>hidden</script>]]></content:encoded>
      <pubDate>Wed, 01 Jan 2025 08:00:00 +0800</pubDate>
      </item><item><guid isPermaLink="false">abc</guid></item></channel></rss>"""
    (item,) = read(xml, "rss")
    assert item == {
        "uid": "abc",
        "title": "快報 & 其他",
        "url": "https://example.org/item",
        "content": "full",
        "published": "2025-01-01T00:00:00+00:00",
    }
    assert read(xml.replace("full", "edited"), "rss")[0]["uid"] == item["uid"]


def test_atom(read):
    xml = """<feed xmlns="http://www.w3.org/2005/Atom"><title>feed</title>
      <entry><id>urn:issue:1</id><title type="html">&lt;b&gt;Title&lt;/b&gt;</title>
      <updated>2025-01-01T05:00:00-05:00</updated>
      <link rel="self" href="/feed"/><link href="article"/>
      <summary type="html">&lt;b&gt;summary&lt;/b&gt;</summary></entry></feed>"""
    (item,) = read(xml, "rss")
    assert item == {
        "uid": "urn:issue:1",
        "title": "Title",
        "url": "https://example.org/article",
        "content": "summary",
        "published": "2025-01-01T10:00:00+00:00",
    }


def test_fallbacks(read):
    xml = """<rss version="2.0"><channel>
    <item><description>one</description><link>javascript:alert(1)</link></item>
    <item><description>two</description><pubDate>invalid</pubDate></item>
    <item><title>third</title><link>https://example.org/a#third</link></item>
    </channel></rss>"""
    items = read(xml, "rss")
    assert len({i["uid"] for i in items}) == 3
    assert items[0]["url"] == items[1]["url"] == items[1]["published"] == ""
    assert items[2]["url"] == URL.replace("news", "a#third")
    assert all(
        i["title"] and all(isinstance(v, str) for v in i.values()) for i in items
    )
    assert items == read(xml, "rss")


def test_empty_feed(read):
    assert (
        read('<rss version="2.0"><channel><title>empty</title></channel></rss>', "rss")
        == []
    )


@pytest.mark.parametrize(
    "body", ["", "<html>Error</html>", "private", "<rss><channel>"]
)
def test_bad_feed(read, body):
    with pytest.raises(ValueError):
        read(body, "rss")


def test_unknown_kind():
    with pytest.raises(ValueError):
        sources.fetch(URL, "newsletter")


def test_email_size(monkeypatch):
    monkeypatch.setattr(sources, "_MAX_BYTES", 10)
    with pytest.raises(ValueError):
        sources.parse_email(b"Subject: huge\n\nHello")


def test_overlapping_selection(read):
    assert read("<main><p>once</p></main>", selector="main, p")[0]["content"] == "once"


def test_legacy_encoding(read):
    body = "<p>繁體中文</p>".encode("big5")
    assert read(body, charset="big5")[0]["content"] == "繁體中文"


def test_no_error_detail(monkeypatch):
    async def fail(url):
        raise OSError(url)

    monkeypatch.setattr(sources, "_download", fail)
    with pytest.raises(ValueError) as exc:
        sources.fetch(URL + "?access=secret", "rss")
    assert "secret" not in str(exc.value)


def test_limit_inclusive(http, monkeypatch):
    monkeypatch.setattr(sources, "_MAX_BYTES", 6)
    http[1].append(Response())
    assert sources.fetch(URL, "web")[0]["content"] == "hello!"
