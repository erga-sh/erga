.PHONY: all build test lint fmt check

all: check build

build:
	go build -o bin/erga ./cmd/erga

# end-to-end tests run the built binary. go test cannot tell when the
# binary's sources change, so they always run uncached (ADR-0006).
E2E := github.com/erga-sh/erga/tests

test:
	go test -race $$(go list ./... | grep -vx '$(E2E)')
	go test -race -count=1 $(E2E)

lint:
	golangci-lint run

fmt:
	gofmt -w .

check:
	@test -z "$$(gofmt -l .)" || (echo "run 'make fmt' to format:"; gofmt -l .; exit 1)
	go vet ./...
	$(MAKE) test
	$(MAKE) lint

# full CI validation fixture
