from sqlite3 import IntegrityError
from xml.etree import ElementTree as ET

from defusedxml.ElementTree import fromstring
from defusedxml.common import DefusedXmlException

from reader import add_feed, folder_path, settings


def import_opml(db, raw, sources):
    try:
        root = fromstring(raw, forbid_dtd=True)
    except (ET.ParseError, DefusedXmlException, LookupError, UnicodeError) as exc:
        raise ValueError("無法解析 OPML") from exc
    body = root.find("body")
    if root.tag != "opml" or body is None:
        raise ValueError("OPML 缺少 body")
    counts = dict(added=0, duplicates=0, failed=0)

    def visit(parent, folder):
        for node in parent.findall("outline"):
            title = node.get("title") or node.get("text") or ""
            kind = node.get("type", "").lower()
            try:
                if "xmlUrl" in node.attrib or kind in ("rss", "atom", "web", "newsletter"):
                    values = settings(dict(
                        title=title, url=node.get("xmlUrl", ""),
                        kind=kind if kind in ("web", "newsletter") else "rss",
                        selector=node.get("selector", ""), folder=folder,
                        interval=int(node.get("interval", "60")),
                    ), sources)
                    add_feed(db, values)
                    counts["added"] += 1
                else:
                    if not title.strip() or kind in ("link", "include"):
                        raise ValueError
                    path = folder_path(f"{folder}/{title}" if folder else title)
                    if node.find("outline") is None:
                        db.execute("INSERT OR IGNORE INTO empty_folders VALUES (?)", (path,))
                    visit(node, path)
            except IntegrityError:
                counts["duplicates"] += 1
            except ValueError:
                counts["failed"] += 1

    visit(body, "")
    return counts


def export_opml(db):
    root = ET.Element("opml", version="2.0")
    ET.SubElement(ET.SubElement(root, "head"), "title").text = "拾頁 Gleanleaf"
    folders = {"": ET.SubElement(root, "body")}

    def ensure(path):
        if path not in folders:
            parent, _, title = path.rpartition("/")
            folders[path] = ET.SubElement(ensure(parent), "outline", text=title, title=title)
        return folders[path]

    for row in db.execute("SELECT path FROM empty_folders ORDER BY path"):
        ensure(row["path"])
    for feed in db.execute("SELECT * FROM feeds ORDER BY folder,id"):
        attrs = dict(text=feed["title"], title=feed["title"], type=feed["kind"],
                     interval=str(feed["interval"]))
        if feed["url"]:
            attrs["xmlUrl"] = feed["url"]
        if feed["selector"]:
            attrs["selector"] = feed["selector"]
        ET.SubElement(ensure(feed["folder"]), "outline", attrs)
    return ET.tostring(root, encoding="utf-8", xml_declaration=True)
