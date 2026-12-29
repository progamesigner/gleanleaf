import os
import secrets
import sqlite3
import threading
import time
from pathlib import Path

from flask import Flask, Response, abort, request
from werkzeug.exceptions import HTTPException

import opml
from reader import FIELDS, add_feed, database, folder_path, initialize, refresh, settings, store_article


def db_path():
    return os.environ.get("RSS_DB", str(Path(__file__).parent / "instance" / "reader.sqlite3"))


def payload():
    data = request.get_json()
    if not isinstance(data, dict):
        abort(400)
    return data


def upload():
    file = request.files.get("file")
    if file is None:
        raise ValueError("請選擇檔案")
    return file.read()


def number(value, minimum=1, maximum=2**63 - 1):
    if isinstance(value, str) and value.isdecimal():
        value = int(value)
    if type(value) is not int or not minimum <= value <= maximum:
        raise ValueError("數字超出範圍")
    return value


def create_app(config=None):
    app = Flask(__name__)
    app.config.update(DATABASE=db_path(), RSS_PASSWORD=os.getenv("RSS_PASSWORD"),
                      MAX_CONTENT_LENGTH=10 * 1024 * 1024)
    app.config.update(config or {})
    password = app.config["RSS_PASSWORD"]
    if not password:
        raise RuntimeError("請先設定 RSS_PASSWORD")
    sources = app.config.get("SOURCES")
    if sources is None:
        import sources
    path = app.config["DATABASE"]
    initialize(path)

    @app.before_request
    def authenticate():
        auth = request.authorization
        if not (auth and auth.type == "basic" and auth.username == "reader"
                and secrets.compare_digest((auth.password or "").encode(), password.encode())):
            return {"error": "請先登入"}, 401, {"WWW-Authenticate": 'Basic realm="Gleanleaf", charset="UTF-8"'}
        if request.method not in ("GET", "HEAD", "OPTIONS"):
            if request.headers.get("X-Reader") != "1" or request.headers.get(
                "Origin", request.host_url[:-1]
            ) != request.host_url[:-1]:
                abort(403)

    @app.after_request
    def headers(response):
        response.headers.update({
            "Cache-Control": "no-store",
            "Referrer-Policy": "no-referrer",
            "X-Content-Type-Options": "nosniff",
            "Content-Security-Policy": "default-src 'self'; frame-ancestors 'none'; base-uri 'none'",
        })
        return response

    @app.errorhandler(HTTPException)
    def http_error(error):
        return {"error": {400: "請求格式有誤", 403: "請求未通過驗證", 404: "找不到資料",
                          413: "檔案太大"}.get(error.code, "無法處理請求")}, error.code

    @app.errorhandler(ValueError)
    def invalid(error):
        return {"error": str(error)}, 400

    @app.errorhandler(sqlite3.IntegrityError)
    def duplicate(error):
        return {"error": "已訂閱這個來源"}, 409

    @app.get("/")
    def index():
        return app.send_static_file("index.html")

    @app.get("/api/feeds")
    def feeds():
        with database(path) as db:
            return [dict(row) for row in db.execute("""
                SELECT feeds.*, (SELECT count(*) FROM articles WHERE feed_id=feeds.id AND read=0)
                AS unread FROM feeds ORDER BY folder,title,id
            """)]

    @app.post("/api/feeds")
    def subscribe():
        values = settings(payload(), sources)
        with database(path) as db:
            return {"id": add_feed(db, values)}, 201

    @app.route("/api/feeds/<int:key>", methods=["PATCH", "DELETE"])
    def edit_feed(key):
        with database(path) as db:
            db.execute("BEGIN IMMEDIATE")
            feed = db.execute("SELECT * FROM feeds WHERE id=?", (number(key),)).fetchone()
            if not feed:
                abort(404)
            if request.method == "DELETE":
                db.execute("DELETE FROM feeds WHERE id=?", (key,))
            else:
                original = {field: feed[field] for field in FIELDS}
                values = settings(original | payload(), sources)
                if (values[2] == "newsletter") != (feed["kind"] == "newsletter"):
                    raise ValueError("電子報無法與其他來源互換")
                if values[1:4] != tuple(original.values())[1:4]:
                    db.execute("UPDATE feeds SET error='',last_checked='',last_success='' WHERE id=?", (key,))
                db.execute("""
                    UPDATE feeds SET title=?,url=?,kind=?,selector=?,folder=?,interval=? WHERE id=?
                """, (*values, key))
            return {"id": key}

    @app.get("/api/articles")
    def articles():
        args = request.args
        clauses, params = [], []
        if "feed" in args:
            clauses.append("feed_id=?")
            params.append(number(args["feed"]))
        if "folder" in args:
            folder = folder_path(args["folder"])
            clauses.append("(folder=? OR instr(folder, ? || '/')=1)")
            params.extend((folder, folder))
        if number(args.get("unread", 0), 0, 1):
            clauses.append("read=0")
        params.extend((number(args.get("limit", 50), 1, 500), number(args.get("offset", 0), 0)))
        where = " WHERE " + " AND ".join(clauses) if clauses else ""
        with database(path) as db:
            rows = db.execute("""
                SELECT a.id,feed_id,a.title,a.url,content,published,read
                FROM articles a JOIN feeds f ON f.id=a.feed_id
            """ + where + " ORDER BY a.id DESC LIMIT ? OFFSET ?", params)
            return [dict(row, read=bool(row["read"])) for row in rows]

    @app.route("/api/articles/<int:key>", methods=["PATCH", "DELETE"])
    def edit_article(key):
        with database(path) as db:
            number(key)
            if request.method == "DELETE":
                result = db.execute("""
                    DELETE FROM articles WHERE id=? AND feed_id IN
                    (SELECT id FROM feeds WHERE kind='newsletter')
                """, (key,))
            else:
                data = payload()
                if set(data) != {"read"} or type(data["read"]) is not bool:
                    abort(400)
                result = db.execute("UPDATE articles SET read=? WHERE id=?", (data["read"], key))
            if not result.rowcount:
                abort(404)
            return {"id": key}

    @app.post("/api/refresh")
    def update():
        data = payload() if request.get_data() else {}
        if data.keys() - {"feed_id"}:
            abort(400)
        key = number(data["feed_id"]) if "feed_id" in data else None
        try:
            return refresh(path, sources, key)
        except BlockingIOError:
            return {"error": "正在更新，請稍後再試"}, 409
        except LookupError:
            abort(404)

    @app.post("/api/import")
    def load():
        with database(path) as db:
            return opml.import_opml(db, upload(), sources)

    @app.get("/api/export")
    def export():
        with database(path) as db:
            return Response(opml.export_opml(db), mimetype="application/xml",
                            headers={"Content-Disposition": 'attachment; filename="gleanleaf.opml"'})

    @app.post("/api/newsletter")
    def newsletter():
        item = sources.parse_email(upload())
        with database(path) as db:
            db.execute("BEGIN IMMEDIATE")
            row = db.execute("SELECT id FROM feeds WHERE kind='newsletter'").fetchone()
            key = row[0] if row else add_feed(db, settings({"kind": "newsletter"}, sources))
            return {"feed_id": key, "added": store_article(db, key, item)}

    return app


def schedule(path, sources):
    while True:
        try:
            refresh(path, sources, scheduled=True)
        except Exception:
            print("排程更新失敗，稍後再試", flush=True)
        time.sleep(60)


if __name__ == "__main__":
    from waitress import serve
    import sources

    os.umask(0o077)
    app = create_app()
    port = int(os.getenv("RSS_PORT", "8080"))
    threading.Thread(target=schedule, args=(db_path(), sources), daemon=True).start()
    print(f"拾頁 Gleanleaf · http://127.0.0.1:{port}", flush=True)
    serve(app, host="127.0.0.1", port=port, max_request_body_size=11 * 1024 * 1024)
