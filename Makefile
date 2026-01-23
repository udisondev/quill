.PHONY: proto build test lint clean

MODULE := github.com/quill-im/quill

proto:
	@./scripts/proto-gen.sh

build: proto
	go build -o bin/quill-core ./cmd/quill-core
	go build -o bin/quill-tui ./cmd/quill-tui

test:
	GOEXPERIMENT=synctest go test -v ./...

lint:
	golangci-lint run

clean:
	rm -rf bin/ pkg/core/proto/
