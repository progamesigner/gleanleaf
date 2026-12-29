import argparse
import sqlite3
from contextlib import closing
from pathlib import Path

from app import db_path
from reader import database


def copy_database(source, destination):
    source = Path(source).resolve(strict=True)
    target = Path(destination)
    with closing(sqlite3.connect(source.as_uri() + "?mode=ro", uri=True)) as src:
        if src.execute("PRAGMA user_version").fetchone()[0] != 1:
            raise ValueError("備份格式不符")
        for table in ("feeds", "articles", "empty_folders"):
            src.execute(f"SELECT * FROM {table} LIMIT 0")
        target.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        target.touch(mode=0o600, exist_ok=False)
        with database(target) as dst:
            src.backup(dst)
            if dst.execute("PRAGMA integrity_check").fetchall()[0][0] != "ok" or dst.execute(
                "PRAGMA foreign_key_check"
            ).fetchone():
                raise ValueError("資料庫檢查失敗，請勿使用這份副本")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="拾頁 Gleanleaf SQLite 備份與還原")
    parser.add_argument("action", choices=("backup", "restore"))
    parser.add_argument("file")
    args = parser.parse_args()
    try:
        if args.action == "backup":
            copy_database(db_path(), args.file)
        else:
            copy_database(args.file, db_path())
    except (OSError, sqlite3.Error, ValueError) as exc:
        parser.error(str(exc))
    print("已完成複製並通過 SQLite 完整性檢查")
