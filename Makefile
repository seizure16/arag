GO ?= go
BINARY ?= arag
BUILD_DIR ?= bin
VERSION ?= dev
GO_FILES := $(shell find . -type f -name '*.go' -not -path './vendor/*')

.PHONY: help build install release run test test-race coverage vet format format-check tidy-check check clean

help:
	@echo "Available targets:"
	@echo "  build         Build $(BUILD_DIR)/$(BINARY)"
	@echo "  install       Install arag with the Go toolchain"
	@echo "  release       Build release archives for VERSION=vX.Y.Z"
	@echo "  run           Run arag from source"
	@echo "  test          Run the test suite"
	@echo "  test-race     Run tests with the race detector"
	@echo "  coverage      Write test coverage to coverage.out"
	@echo "  vet           Run go vet"
	@echo "  format        Format Go source files"
	@echo "  check         Run all required local checks"
	@echo "  clean         Remove generated build and coverage files"

build:
	mkdir -p $(BUILD_DIR)
	$(GO) build -trimpath -ldflags "-X main.version=$(VERSION)" -o $(BUILD_DIR)/$(BINARY) ./cmd/arag

install:
	$(GO) install -ldflags "-X main.version=$(VERSION)" ./cmd/arag

release:
	@if [ "$(VERSION)" = "dev" ]; then \
		echo "VERSION must be a release tag such as v0.1.0"; \
		exit 1; \
	fi
	GO="$(GO)" ./scripts/build-release.sh "$(VERSION)"

run:
	$(GO) run ./cmd/arag

test:
	$(GO) test ./...

test-race:
	$(GO) test -race ./...

coverage:
	$(GO) test -coverprofile=coverage.out ./...

vet:
	$(GO) vet ./...

format:
	gofmt -w $(GO_FILES)

format-check:
	@files="$$(gofmt -l $(GO_FILES))"; \
	if [ -n "$$files" ]; then \
		echo "The following files need formatting:"; \
		echo "$$files"; \
		exit 1; \
	fi

tidy-check:
	$(GO) mod tidy -diff

check: format-check tidy-check vet test

clean:
	rm -rf $(BUILD_DIR) dist coverage.out
