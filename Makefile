BINARY := freepass-wifi
VERSION ?= 0.1.0-linux
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test vet linux-amd64 linux-arm64 clean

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

clean:
	rm -rf bin/
