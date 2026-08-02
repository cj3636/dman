GO ?= go
GOFILES := $(shell find cmd internal -type f -name '*.go')

VERSION ?= dev
COMMIT ?= unknown
BUILD_TIME ?= unknown
LDFLAGS = -X git.tyss.io/cj3636/dman/internal/buildinfo.Version=$(VERSION) -X git.tyss.io/cj3636/dman/internal/buildinfo.Commit=$(COMMIT) -X git.tyss.io/cj3636/dman/internal/buildinfo.BuildTime=$(BUILD_TIME)

.PHONY: build fmt check-fmt vet staticcheck test test-race coverage check

build:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/dman ./cmd/dman

fmt:
	gofmt -w $(GOFILES)

check-fmt:
	@test -z "$$(gofmt -l $(GOFILES))"

vet:
	$(GO) vet ./...

staticcheck:
	staticcheck ./...

test:
	$(GO) test ./...

test-race:
	$(GO) test -race ./...

coverage:
	$(GO) test -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out

check: check-fmt vet staticcheck test test-race build
