# Back up and restore Gleanleaf

Check the database path first. Store snapshots on an encrypted disk with
restricted access. They can contain private feed URLs, old articles and device
grants. Restoring a snapshot also restores tokens that were valid at the time.

## SQLite

Run this in Bash from the server's working directory with the same
`GLEANLEAF_DB` setting. Python 3's SQLite backup API takes a consistent copy
while the server runs. Copying the main file alone can miss writes in the WAL.
The source must exist and the script refuses to overwrite a snapshot.

```bash
umask 077
export SNAPSHOT="$HOME/gleanleaf-$(date +%Y%m%d-%H%M%S).sqlite3"
python3 - <<'PY'
import os, sqlite3
from pathlib import Path
src = Path(os.getenv("GLEANLEAF_DB") or "instance/gleanleaf.sqlite3").resolve(strict=True)
dst = Path(os.environ["SNAPSHOT"])
dst.touch(mode=0o600, exist_ok=False)
with sqlite3.connect(src.as_uri() + "?mode=ro", uri=True) as db, sqlite3.connect(dst) as copy:
    db.backup(copy)
    if copy.execute("PRAGMA integrity_check").fetchall() != [("ok",)]:
        raise SystemExit("Backup failed the integrity check")
    if copy.execute("PRAGMA foreign_key_check").fetchall():
        raise SystemExit("Backup has foreign key violations")
print(dst)
PY
```

Copy the verified snapshot into a new directory. Keep both originals.

```bash
mkdir -m 700 "$HOME/gleanleaf-restored" &&
  cp "$SNAPSHOT" "$HOME/gleanleaf-restored/reader.sqlite3" &&
  export GLEANLEAF_DB="$HOME/gleanleaf-restored/reader.sqlite3"
```

## PostgreSQL

Use client tools matching the server version. Set the host and user through
libpq environment variables or a service file. This example backs up a live
database named `gleanleaf`.

```bash
umask 077
snapshot="$HOME/gleanleaf-$(date +%Y%m%d-%H%M%S).dump"
pg_dump -Fc -d gleanleaf -f "$snapshot"
```

Restoring requires permission to create a database. In the same shell, run

```bash
createdb gleanleaf_restored &&
  pg_restore --exit-on-error --no-owner -d gleanleaf_restored "$snapshot"
```

Set `GLEANLEAF_DB` to the full URL of the restored database.

## Switch databases

Stop the original processes before switching. For either database, start
only `api` and check folders, articles, unread counts, stars and devices.
Revoke any devices you no longer use. If you went back in time, reconcile
pending changes on each device before [clearing its cache](offline.md) and
syncing from scratch. Then start the scheduler and worker. To roll back,
stop the processes and restore the original connection settings.
