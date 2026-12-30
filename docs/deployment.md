# Run Gleanleaf

Run commands from the repository root. Docker builds use BuildKit and download
base images and packages on the first build.

## One machine with SQLite

In Bash or Zsh, enter a password when the first command waits for input.

```sh
IFS= read -rs GLEANLEAF_PASSWORD
echo
export GLEANLEAF_PASSWORD
docker compose up -d --build
```

Open [Gleanleaf](http://127.0.0.1:8080/) and sign in as `reader` with that
password. [Compose](../compose.yaml) binds only to loopback. Run one copy of
the default `all-in-one` image. It embeds the site in Go and starts
`gleanleaf serve`. The named volume `data` holds `/data/gleanleaf.sqlite3`.
Run `docker compose stop` before backing up the whole volume. Give UID 10001
write access if you bind a host directory. With plain `docker run`, omitting
a mount for `/data` creates an anonymous volume.

Both image targets include web dependency notices in `/licenses/web`.
The combined image includes Go notices in `/licenses/go` and dependency notices under `/licenses` by module path.

## Server settings

| Variable | Default and use |
| --- | --- |
| `GLEANLEAF_PASSWORD` | Required for `serve` and `api`. Neither starts with an empty password. |
| `GLEANLEAF_ADDR` | `127.0.0.1:8080` outside Docker |
| `GLEANLEAF_DB` | `instance/gleanleaf.sqlite3` relative to the working directory, an absolute SQLite path or a PostgreSQL URL |
| `GLEANLEAF_ORIGIN` | Same origin by default. Allow one additional origin such as `https://reader.example.org` without a path or trailing slash. |

Use HTTP only on loopback and HTTPS elsewhere. Behind a reverse proxy, preserve
`Host` and `Authorization` and set `GLEANLEAF_ORIGIN` to the public web origin
before starting the server.

SQLite uses WAL and `synchronous=FULL`. Use persistent local storage and
create the parent directory for a custom path first.

## Serve the site separately

```sh
docker build --target static -t gleanleaf-web .
docker run --rm -p 127.0.0.1:8081:8080 gleanleaf-web
```

Open [the static site](http://127.0.0.1:8081/) and enter the address of an
existing reader service. This image runs only [Nginx](../deploy/nginx.conf).
You can also unpack `gleanleaf-web.zip` at your site root and route SPA paths
back to `index.html`. The browser contacts the backend directly. Allow the
site's origin, methods and headers for [cross-origin requests](backends.md).
Alternatively, proxy `/api/v1/` to Gleanleaf on the same origin, serve all
other paths from the static site and leave the server address blank.

## Share PostgreSQL across hosts

Create a dedicated empty database and grant the application role permission
to create tables in its schema. Set `GLEANLEAF_DB` to a URL reachable from
the container, such as `postgresql://reader@db.example.org/gleanleaf?sslmode=verify-full`.
Supply passwords or credential-bearing URLs through deployment secrets.
Keep them out of code and logs. Run the Compose commands above or split the
processes below. Changing the URL does not migrate SQLite data.

## Split processes on Kubernetes

`serve` runs the API, scheduler and worker together. Stop it before splitting
them to avoid duplicate schedulers. Each database process checks the schema
version and applies migrations at startup. [Back up](backup.md) before upgrading.

Use the same `all-in-one` image and PostgreSQL database throughout. Keep the
image entrypoint and set container `args` as follows. Inject `GLEANLEAF_DB`
from a Secret. Also set `GLEANLEAF_PASSWORD` and the public `GLEANLEAF_ORIGIN`
for the API. Expose only the API through HTTPS Ingress.

| Workload | Args | Role |
| --- | --- | --- |
| Job | `["migrate"]` | Initialize or upgrade the database and exit. Wait for success before starting the deployments on each upgrade. |
| Deployment | `["api"]` | Serve the site, native API and compatibility endpoints. Point the Service at port 8080. |
| Deployment | `["scheduler"]` | Queue due feeds at startup and every minute. Use one replica with the Recreate strategy. |
| Deployment | `["worker"]` | Claim jobs and refresh articles. Start with one replica. |

Each source has at most one job. Each worker process fetches up to five
different hosts concurrently and serializes requests per host. Use one worker
to enforce that order across the installation. A failure leaves existing
articles and the last success time intact. The worker retries after 30 seconds
and again after another 60 seconds. If a process stops, another worker can
take over when the two-minute lease expires.
