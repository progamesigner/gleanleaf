# Gleanleaf (拾頁)

Gleanleaf is a personal feed reader. Follow RSS and Atom feeds, track changes to web pages, and import newsletters from `.eml` files.

## Getting Started

Use the [Go branch](https://github.com/progamesigner/gleanleaf/tree/go) for the primary implementation. It includes a web reader, supports SQLite and PostgreSQL, and works with Google Reader and Fever clients.

The [Python branch](https://github.com/progamesigner/gleanleaf/tree/python) contains the original SQLite prototype.

## Moving from Python to Go

The two versions use different database schemas. Keep a backup of your Python database and start Go with a new database. Export your subscriptions as OPML from Python and import them into Go. OPML preserves folders and refresh intervals but leaves articles and read status behind.
