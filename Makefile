BINARY := freepass-wifi
VERSION ?= dev
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test vet linux-amd64 linux-arm64 dist clean

build:
	go build -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/freepass-wifi

test:
	go test -v -race ./...

vet:
	go vet ./...

linux-amd64:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o bin/$(BINARY)-linux-amd64 ./cmd/freepass-wifi

linux-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o bin/$(BINARY)-linux-arm64 ./cmd/freepass-wifi

# dist/freepass-wifi-linux-<arch>.tar.gz holds freepass-wifi and install.sh at
# its top; each has a sha256sum-format .sha256 beside it.
dist: linux-amd64 linux-arm64
	rm -rf dist
	set -e; for arch in amd64 arm64; do \
		name=$(BINARY)-linux-$$arch; \
		mkdir -p dist/$$name; \
		install -m 0755 bin/$$name dist/$$name/$(BINARY); \
		install -m 0755 packaging/install.sh dist/$$name/install.sh; \
		tar -czf dist/$$name.tar.gz --owner=0 --group=0 -C dist/$$name $(BINARY) install.sh; \
		(cd dist && sha256sum $$name.tar.gz > $$name.tar.gz.sha256); \
		rm -r dist/$$name; \
	done

clean:
	rm -rf bin/ dist/
