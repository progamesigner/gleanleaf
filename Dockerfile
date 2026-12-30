# syntax=docker/dockerfile:1

FROM node:24-bookworm-slim AS ui
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
RUN mkdir -p /out/licenses/web && cd node_modules \
 && find . -type f \( -iname 'licen[cs]e*' -o -iname 'copying*' -o -iname 'notice*' -o -iname 'patents*' \) -exec cp --parents {} /out/licenses/web/ \;
COPY web ./
RUN npm run build && test -s build/index.html

FROM nginxinc/nginx-unprivileged:stable-alpine AS static
COPY deploy/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=ui /src/web/build /srv/gleanleaf
COPY --from=ui /out/licenses /licenses
COPY LICENSE /licenses/gleanleaf/LICENSE
EXPOSE 8080

FROM golang:1.27.5-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY cmd ./cmd
COPY internal ./internal
RUN mkdir -p /out/licenses/go /out/data && cp "$(go env GOROOT)/LICENSE" "$(go env GOROOT)/PATENTS" /out/licenses/go/
RUN go mod vendor -o /tmp/vendor && cd /tmp/vendor \
 && find . -type f \( -name 'LICEN[CS]E*' -o -name 'COPYING*' -o -name 'NOTICE*' -o -name 'PATENTS*' \) -exec cp --parents {} /out/licenses/ \;
COPY --from=ui /src/web/build web/build
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go build -mod=readonly -tags web -trimpath -ldflags="-s -w" -o /out/gleanleaf ./cmd/gleanleaf

FROM debian:trixie-slim AS all-in-one
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/gleanleaf /usr/local/bin/gleanleaf
COPY --from=build /out/licenses /licenses
COPY --from=ui /out/licenses /licenses
COPY LICENSE /licenses/gleanleaf/LICENSE
# A new volume inherits this directory's owner so SQLite can create its WAL files.
COPY --from=build --chown=10001:10001 /out/data /data
VOLUME /data
ENV GLEANLEAF_ADDR=0.0.0.0:8080 GLEANLEAF_DB=/data/gleanleaf.sqlite3
EXPOSE 8080
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/gleanleaf"]
CMD ["serve"]
