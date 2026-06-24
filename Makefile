BINARY  := gt
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -ldflags "-X main.Version=$(VERSION)"

.PHONY: build test test-race test-cover lint fmt vet clean install

build:
	go build $(LDFLAGS) -o $(BINARY) ./cmd/gt

install:
	go install $(LDFLAGS) ./cmd/gt

test:
	go test ./...

test-race:
	go test -race ./...

test-cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html
	@echo "coverage report: coverage.html"

fmt:
	go fmt ./...

vet:
	go vet ./...

lint: fmt vet
	@which golangci-lint > /dev/null 2>&1 || { echo "install golangci-lint: https://golangci-lint.run/usage/install/"; exit 1; }
	golangci-lint run ./...

clean:
	rm -f $(BINARY) coverage.out coverage.html

all: fmt vet test build
