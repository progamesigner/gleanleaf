import io
import os
import subprocess
import sys
from base64 import b64encode
from pathlib import Path
from xml.etree import ElementTree as ET

import pytest

from app import create_app
from reader import refresh


class FakeSources:
    version = "a"
    error = None

    def validate_url(self, url):
        if not url.startswith("https://"):
            raise ValueError("網址有誤")
        return url

    def fetch(self, url, kind, selector=""):
        if self.error:
            raise self.error
        return [dict(uid=self.version, title="標題", content=self.version, url=url, published="")]

    def parse_email(self, raw):
        return self.fetch("", "newsletter")[0]


@pytest.fixture
def config(tmp_path):
    return dict(TESTING=True, DATABASE=tmp_path / "test.db", RSS_PASSWORD="test", SOURCES=FakeSources())


def client(config):
    c = create_app(config).test_client()
    c.environ_base.update(HTTP_AUTHORIZATION="Basic " + b64encode(b"reader:test").decode(),
                          HTTP_X_READER="1")
    return c


@pytest.fixture
def api(config):
    return client(config)


def upload(api, raw, endpoint="import"):
    name = "test.eml" if endpoint == "newsletter" else "test.opml"
    return api.post("/api/" + endpoint, data={"file": (io.BytesIO(raw), name)})


def test_auth(config):
    with pytest.raises(RuntimeError):
        create_app(config | {"RSS_PASSWORD": ""})
    c = create_app(config).test_client()
    for url in ("/", "/static/index.html", "/api/export", "/api/articles"):
        assert c.get(url).status_code == 401
    assert c.post("/api/refresh", auth=("reader", "test")).status_code == 403
    assert client(config).post("/api/refresh", headers={"Origin": "https://else.test"}).status_code == 403


@pytest.mark.parametrize("count", [50, 150])
def test_roundtrip_capacity(count, api, config, tmp_path):
    expected = {}
    root = ET.Element("opml", version="2.0")
    body = ET.SubElement(root, "body")
    ET.SubElement(body, "outline", text="空資料夾")
    for i in range(count):
        parent = body
        folder = ""
        if i % 5:
            folder = f"閱讀 & 筆記/{i % 5}/最新"
            for title in folder.split("/"):
                parent = ET.SubElement(parent, "outline", text=title)
        url = f"https://example.test/{i}?a=1&b=2"
        expected[url] = (f"來源 {i}", folder)
        ET.SubElement(parent, "outline", text=f"來源 {i}", xmlUrl=url)
    ET.SubElement(body, "outline", type="rss", xmlUrl="invalid")
    assert upload(api, ET.tostring(root)).json == dict(added=count, duplicates=0, failed=1)
    exported = api.get("/api/export").data
    assert ET.fromstring(exported).find("./body/outline[@text='空資料夾']") is not None
    assert upload(api, exported).json == dict(added=0, duplicates=count, failed=0)
    other = client(config | {"DATABASE": tmp_path / "second.db"})
    assert upload(other, exported).json == dict(added=count, duplicates=0, failed=0)
    for c in (api, other):
        feeds = c.get("/api/feeds").json
        assert len(feeds) == count
        assert {f["url"]: (f["title"], f["folder"]) for f in feeds} == expected
    assert api.post("/api/refresh").json["added"] == count
    assert api.post("/api/refresh", json={}).json["added"] == 0
    articles = sum([api.get(f"/api/articles?offset={i}").json for i in range(0, count, 50)], [])
    assert len({a["feed_id"] for a in articles}) == len(articles) == count
    assert len(api.get("/api/articles?folder=閱讀 %26 筆記&limit=150").json) == count * 4 // 5


def test_restart_scheduler_backup_restore(api, config, tmp_path):
    feed = dict(title="站台", url="https://example.test", folder="a/b", interval=15)
    assert api.post("/api/feeds", json=feed).status_code == 201
    assert api.post("/api/feeds", json=feed).status_code == 409
    assert api.patch("/api/feeds/1", json={"interval": 20}).status_code == 200
    path, sources = config["DATABASE"], config["SOURCES"]
    assert refresh(path, sources, scheduled=True)["checked"] == 1
    assert refresh(path, sources, scheduled=True)["checked"] == 0
    assert api.get("/api/feeds").json[0]["unread"] == 1
    success = api.get("/api/feeds").json[0]["last_success"]
    assert success
    sources.error = ValueError("逾時")
    assert api.post("/api/refresh", json={"feed_id": 1}).json["failed"] == 1
    status = api.get("/api/feeds").json[0]
    assert status["error"] == "逾時" and status["last_success"] == success < status["last_checked"]
    sources.error = None
    assert api.post("/api/refresh").json["added"] == 0
    assert api.patch("/api/articles/1", json={"read": True}).status_code == 200
    feeds = client(config).get("/api/feeds").json
    assert feeds[0]["unread"] == 0 and feeds[0]["interval"] == 20 and not feeds[0]["error"]
    assert client(config).get("/api/articles?unread=1").json == []
    backup = tmp_path / "snapshot.db"
    restored = tmp_path / "restored.db"
    for command, dest in [("backup", path), ("restore", restored), ("restore", restored)]:
        exists = command == "restore" and dest.exists()
        result = subprocess.run(
            [sys.executable, str(Path(__file__).parents[1] / "backup.py"), command, str(backup)],
            env=dict(os.environ, RSS_DB=str(dest)), capture_output=True,
        )
        assert (result.returncode != 0) == exists, result.stderr
    other = client(config | {"DATABASE": restored})
    assert other.get("/api/feeds").json == feeds
    assert other.get("/api/articles").json == api.get("/api/articles").json
    assert other.get("/api/articles").json[0]["read"] is True
    assert other.patch("/api/articles/1", json={"read": False}).status_code == 200
    assert other.get("/api/articles?feed=1&folder=a&unread=1").json[0]["read"] is False
    assert other.delete("/api/articles/1").status_code == 404
    assert other.delete("/api/feeds/1").status_code == 200
    assert other.get("/api/articles").json == []
    assert api.get("/api/articles").json[0]["read"] is True


def test_web_and_newsletter(api, config, tmp_path):
    feed = dict(url="https://example.test", kind="web", selector="#news", interval=30)
    assert api.post("/api/feeds", json=feed).status_code == 201
    for version in "aabba":
        config["SOURCES"].version = version
        api.post("/api/refresh")
    assert [a["content"] for a in api.get("/api/articles").json] == ["a", "b", "a"]
    for expected in (1, 0):
        result = upload(api, b"message", "newsletter").json
        assert result["added"] == expected
    article = api.get("/api/articles?feed=2").json[0]
    assert api.delete(f"/api/articles/{article['id']}").status_code == 200
    assert api.get("/api/articles?feed=2").json == []
    assert api.post("/api/refresh").json["checked"] == 1
    other = client(config | {"DATABASE": tmp_path / "new.db"})
    assert upload(other, api.get("/api/export").data).json["added"] == 2
    web = next(f for f in other.get("/api/feeds").json if f["kind"] == "web")
    assert feed.items() <= web.items()


@pytest.mark.parametrize("data", [{"url": "invalid"}, {"interval": True}, {"kind": "facebook"},
                                  {"folder": "a//b"}, {"interval": 0}, {"selector": 1}])
def test_validation(api, data):
    response = api.post("/api/feeds", json={"url": "https://example.test"} | data)
    assert response.status_code == 400 and response.json["error"]


@pytest.mark.parametrize("raw", [b"<opml>", b"<!DOCTYPE opml><opml><body/></opml>", b"<no/>"])
def test_invalid_opml(api, raw):
    assert upload(api, raw).status_code == 400
    assert api.get("/api/feeds").json == []


def test_online_backup_includes_uncheckpointed_writes(config, tmp_path):
    from backup import copy_database
    from reader import database

    api = client(config)
    path = config["DATABASE"]
    snapshot = tmp_path / "online.db"
    restored = tmp_path / "copy.db"
    with database(path) as keeper:
        assert keeper.execute("PRAGMA journal_mode").fetchone()[0] == "wal"
        assert keeper.execute("PRAGMA synchronous").fetchone()[0] == 2
        keeper.execute("BEGIN")
        assert keeper.execute("SELECT count(*) FROM feeds").fetchone()[0] == 0
        assert api.post("/api/feeds", json={"url": "https://example.test"}).status_code == 201
        assert api.post("/api/refresh").json["added"] == 1
        assert api.patch("/api/articles/1", json={"read": True}).status_code == 200
        assert Path(f"{path}-wal").stat().st_size > 0
        copy_database(path, snapshot)
        copy_database(snapshot, restored)
        other = client(config | {"DATABASE": restored})
        assert other.get("/api/feeds").json == api.get("/api/feeds").json
        assert other.get("/api/articles").json[0]["read"] is True
