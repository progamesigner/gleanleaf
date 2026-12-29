"""Public source retrieval and local newsletter import."""

import asyncio
import re
import socket
from datetime import UTC, datetime
from email import policy
from email.parser import BytesParser
from hashlib import sha256
from io import BytesIO
from ipaddress import ip_address, ip_network
from urllib.parse import urljoin

import aiohttp
import feedparser
from bs4 import BeautifulSoup
from yarl import URL

_MAX_BYTES = 5 * 1024 * 1024
_TIMEOUT = 15
_REDIRECTS = 4


def _fingerprint(text):
    return sha256(text.encode()).hexdigest()


def _visible(doc):
    for node in doc.select("script, style, template, noscript, title, head, [hidden]"):
        node.decompose()


def _text(node):
    return " ".join(node.get_text(" ", strip=True).split())


def _plain(html):
    if "<" not in html and "&" not in html:
        return html.strip()
    doc = BeautifulSoup(html, "html.parser")
    _visible(doc)
    return _text(doc)


def _web(url, raw, charset, selector):
    doc = BeautifulSoup(raw, "html.parser", from_encoding=charset or "utf-8")
    title = _text(doc.title) if doc.title else ""
    _visible(doc)
    try:
        nodes = doc.select(selector) if selector else [doc]
    except (SyntaxError, NotImplementedError, ValueError, TypeError):
        raise _SourceError("CSS 選擇器格式錯誤。") from None
    selected = {id(node) for node in nodes}
    roots = (node for node in nodes if not any(id(p) in selected for p in node.parents))
    content = " ".join(filter(None, map(_text, roots)))
    if not content:
        raise _SourceError("找不到可讀的網頁內容，請檢查選擇器。")
    return {
        "uid": _fingerprint(content),
        "title": title or URL(url).host,
        "url": url,
        "content": content,
        "published": "",
    }


def parse_email(raw: bytes) -> dict:
    if not isinstance(raw, bytes) or not 0 < len(raw) <= _MAX_BYTES:
        raise ValueError("郵件是空的或超過大小限制。")
    try:
        msg = BytesParser(policy=policy.default).parsebytes(raw)
        if not msg.keys():
            raise ValueError
        for subtype in ("plain", "html"):
            part = msg.get_body(preferencelist=(subtype,))
            if part:
                content = part.get_content().strip()
                if subtype == "html":
                    content = _plain(content)
                if content:
                    break
        else:
            raise ValueError
        date = getattr(msg.get("Date"), "datetime", None)
        if date and not date.tzinfo:
            date = date.replace(tzinfo=UTC)
        uid = str(msg.get("Message-ID", "")).strip()
        return {
            "uid": _fingerprint(uid) if uid else sha256(raw).hexdigest(),
            "title": str(msg.get("Subject", "")).strip() or "（無主旨）",
            "url": "",
            "content": content,
            "published": date.astimezone(UTC).isoformat() if date else "",
        }
    except Exception:  # noqa: BLE001 - MIME errors may include private headers.
        raise ValueError("無法讀取郵件，請匯入含有文字內容的 .eml 檔。") from None


def _public(address):
    ip = ip_address(address)
    if not ip.is_global or ip.is_multicast or ip.is_reserved or "%" in address:
        raise ValueError("僅限公開網路位址。")
    if ip.version == 6 and (
        ip not in ip_network("2000::/3") or ip.sixtofour or ip.teredo
    ):
        raise ValueError("僅限公開網路位址。")


def validate_url(url: str) -> str:
    try:
        if not isinstance(url, str) or re.search(r"[\s\x00-\x1f\x7f\\]", url):
            raise ValueError
        parsed = URL(url)
        if (
            parsed.scheme not in ("http", "https")
            or parsed.raw_user is not None
            or parsed.raw_password is not None
            or not parsed.port
        ):
            raise ValueError
        host = (parsed.raw_host or "").removesuffix(".")
        if ":" in host or re.fullmatch(r"[0-9.]+", host):
            _public(host)
        else:
            if (
                len(host) > 253
                or "." not in host
                or not all(
                    re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?", label)
                    for label in host.split(".")
                )
            ):
                raise ValueError
            if re.fullmatch(r"(?:0x[0-9a-f]+|[0-9]+)", host.split(".")[-1]):
                raise ValueError
            if host.endswith((".localhost", ".local", ".onion")):
                raise ValueError
    except (ValueError, TypeError, OverflowError):
        raise ValueError("請提供有效的公開 HTTP 或 HTTPS 網址。") from None
    for domain in (
        "facebook.com",
        "facebook.net",
        "fb.com",
        "fb.watch",
        "fb.me",
        "fbcdn.net",
    ):
        if host == domain or host.endswith("." + domain):
            raise ValueError("不支援抓取 Facebook 內容。")
    return str(parsed.with_fragment(None))


class _PublicResolver(aiohttp.AsyncResolver):
    async def resolve(self, host, port=0, family=socket.AF_UNSPEC):
        # The connector dials these numeric answers while retaining the hostname for TLS.
        answers = await super().resolve(host, port, family)
        for answer in answers:
            _public(answer["host"])
        return answers


class _SourceError(ValueError):
    pass


async def _download(url):
    resolver = _PublicResolver()
    try:
        connector = aiohttp.TCPConnector(resolver=resolver, use_dns_cache=False)
        async with (
            asyncio.timeout(_TIMEOUT),
            aiohttp.ClientSession(
                connector=connector,
                auto_decompress=False,
                headers={"Accept-Encoding": "identity"},
                cookie_jar=aiohttp.DummyCookieJar(),
                trust_env=False,
            ) as session,
        ):
            for _ in range(_REDIRECTS + 1):
                async with session.get(url, allow_redirects=False) as response:
                    if response.status in (301, 302, 303, 307, 308):
                        location = response.headers.get("Location")
                        if not location:
                            raise _SourceError("來源未提供重新導向網址。")
                        url = validate_url(urljoin(url, location))
                        continue
                    if response.status != 200:
                        raise _SourceError(f"來源回應 HTTP {response.status}。")
                    if (
                        response.headers.get("Content-Encoding", "identity").lower()
                        != "identity"
                    ):
                        raise _SourceError("不支援壓縮的來源回應。")
                    body = bytearray()
                    async for chunk in response.content.iter_chunked(65536):
                        if len(body) + len(chunk) > _MAX_BYTES:
                            raise _SourceError("來源內容超過大小限制。")
                        body.extend(chunk)
                    return url, bytes(body), response.charset
            raise _SourceError("重新導向次數過多。")
    finally:
        await resolver.close()


def fetch(url: str, kind: str, selector: str = "") -> list[dict]:
    if kind not in ("web", "rss"):
        raise ValueError("不支援的來源類型。")
    url = validate_url(url)
    try:
        url, raw, charset = asyncio.run(_download(url))
    except TimeoutError:
        raise ValueError("讀取來源逾時。") from None
    except _SourceError:
        raise
    except (aiohttp.ClientError, OSError, ValueError, RuntimeError):
        raise ValueError("無法連線至公開來源。") from None
    try:
        if kind == "web":
            return [_web(url, raw, charset, selector)]
        return _rss(url, raw, charset)
    except _SourceError:
        raise
    except Exception:  # noqa: BLE001 - Parser errors may include private content.
        raise ValueError("無法解析來源內容。") from None


def _article_link(base, link):
    if not link:
        return ""
    try:
        target = urljoin(base, link)
        validate_url(target)
        return target
    except ValueError:
        return ""


def _rss(url, raw, charset):
    headers = {"content-type": f"application/xml; charset={charset}"} if charset else {}
    # A stream prevents feedparser from treating untrusted input as a URL or filename.
    feed = feedparser.parse(BytesIO(raw), response_headers=headers)
    if not feed.version.startswith(("rss", "atom")) or (feed.bozo and not feed.entries):
        raise _SourceError("無法辨識 RSS 或 Atom 來源。")
    articles = {}
    for entry in feed.entries:
        link = _article_link(url, entry.get("link"))
        content = next(
            (
                p.value
                for p in entry.get("content", [])
                if p.type in ("text/plain", "text/html", "application/xhtml+xml")
                and p.value
            ),
            entry.get("summary", ""),
        )
        content = _plain(content)
        title = _plain(entry.get("title", "")) or content[:100] or link
        if not title:
            continue
        date = entry.get("published_parsed") or dict.get(entry, "updated_parsed")
        published = ""
        if date:
            try:
                published = datetime(*date[:6], tzinfo=UTC).isoformat()
            except (ValueError, OverflowError):
                pass
        uid = (
            entry.get("id")
            or link
            or _fingerprint(f"{title}\x00{content}\x00{published}")
        )
        articles.setdefault(
            uid,
            {
                "uid": uid,
                "title": title,
                "url": link,
                "content": content,
                "published": published,
            },
        )
    return list(articles.values())
