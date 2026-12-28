.PHONY: build build-web test test-cross run clean

GRAMMAR_TAGS := grammar_subset grammar_subset_go grammar_subset_java grammar_subset_typescript grammar_subset_tsx
LDFLAGS := -s -w

build-web:
	cd web && pnpm install --frozen-lockfile || pnpm install
	cd web && pnpm build
	rm -rf internal/server/webdist/assets internal/server/webdist/index.html
	mkdir -p internal/server/webdist
	cp -R web/dist/. internal/server/webdist/

build: build-web
	mkdir -p bin
	CGO_ENABLED=0 go build -tags "$(GRAMMAR_TAGS)" -trimpath -ldflags "$(LDFLAGS)" -o bin/catscoop ./cmd/catscoop

build-go:
	mkdir -p bin
	CGO_ENABLED=0 go build -tags "$(GRAMMAR_TAGS)" -trimpath -ldflags "$(LDFLAGS)" -o bin/catscoop ./cmd/catscoop

test:
	go vet -tags "$(GRAMMAR_TAGS)" ./...
	go test -tags "$(GRAMMAR_TAGS)" -race ./...

test-cross:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags "$(GRAMMAR_TAGS)" -trimpath -ldflags "$(LDFLAGS)" -o /tmp/catscoop-linux-amd64 ./cmd/catscoop
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -tags "$(GRAMMAR_TAGS)" -trimpath -ldflags "$(LDFLAGS)" -o /tmp/catscoop-windows-amd64.exe ./cmd/catscoop
	rm -f /tmp/catscoop-linux-amd64 /tmp/catscoop-windows-amd64.exe

clean:
	rm -rf bin internal/server/webdist/assets internal/server/webdist/index.html
