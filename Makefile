.PHONY: all build test lint fmt check

all: check build

build:
	go build -o bin/erga ./cmd/erga

test:
	go test -race ./...

lint:
	golangci-lint run

fmt:
	gofmt -w .

check:
	@test -z "$$(gofmt -l .)" || (echo "run 'make fmt' to format:"; gofmt -l .; exit 1)
	go vet ./...
	$(MAKE) test
	$(MAKE) lint
