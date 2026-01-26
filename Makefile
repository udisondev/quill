.PHONY: proto build build-cluster-dev test lint clean certs-dev cluster-dev cluster-dev-encrypt clean-dev

MODULE := github.com/quill-im/quill
N ?= 3

proto:
	@./scripts/proto-gen.sh

build: proto
	go build -o bin/quill-core ./cmd/quill-core
	go build -o bin/quill-tui ./cmd/quill-tui

build-cluster-dev:
	go build -o bin/cluster-dev ./cmd/cluster-dev

test:
	GOEXPERIMENT=synctest go test -v ./...

lint:
	golangci-lint run

clean:
	rm -rf bin/ pkg/core/proto/

# Dev cluster targets
certs-dev:
	@./scripts/gen-dev-certs.sh $(N)

cluster-dev: build certs-dev build-cluster-dev
	@exec ./bin/cluster-dev -n $(N)

cluster-dev-encrypt: build certs-dev build-cluster-dev
	@exec ./bin/cluster-dev -n $(N) -e

clean-dev:
	@rm -rf .dev/
	@echo "✓ Cleaned .dev/ directory"
