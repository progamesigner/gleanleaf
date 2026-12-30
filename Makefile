.PHONY: check web build package

check:
	go test ./...
	go vet ./...
	go run ./cmd/gleanleaf openapi | node web/src/lib/backends/types.mjs --check
	node --test web/src/lib/backends/index.test.ts

web:
	cd web && npm ci --no-audit --no-fund && npm run check && npm run build

build: web
	CGO_ENABLED=1 go build -tags web -trimpath -o gleanleaf ./cmd/gleanleaf

package: web
	mkdir -p dist
	git -c core.attributesFile=/dev/null archive --format=zip --prefix=gleanleaf/ -o dist/gleanleaf-source.zip HEAD
	cd web/build && zip -qr - . > ../../dist/gleanleaf-web.zip
	GIT_DIR="$$(git rev-parse --absolute-git-dir)" GIT_WORK_TREE="$(CURDIR)" \
	CGO_ENABLED=1 go build -trimpath -tags 'web netgo osusergo sqlite_omit_load_extension' \
		-ldflags '-s -w -linkmode external -extldflags -static' -o dist/gleanleaf-linux-amd64 ./cmd/gleanleaf
	dist/gleanleaf-linux-amd64 openapi > dist/openapi.json
	cd dist && sha256sum gleanleaf-source.zip gleanleaf-web.zip gleanleaf-linux-amd64 openapi.json > SHA256SUMS
