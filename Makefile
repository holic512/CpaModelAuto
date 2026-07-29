GO ?= go
GOOS := $(shell $(GO) env GOOS)
GOARCH := $(shell $(GO) env GOARCH)

ifeq ($(GOOS),darwin)
PLUGIN_EXT := .dylib
else ifeq ($(GOOS),windows)
PLUGIN_EXT := .dll
else
PLUGIN_EXT := .so
endif

DIST_DIR := dist/$(GOOS)-$(GOARCH)
PLUGIN_BIN := $(DIST_DIR)/model-auto-router$(PLUGIN_EXT)
CPA_PLUGIN_DIR ?= plugins

.PHONY: build install test race vet verify export-training

build:
	mkdir -p $(DIST_DIR)
	CGO_ENABLED=1 $(GO) build -trimpath -buildmode=c-shared -ldflags "-s -w" -o $(PLUGIN_BIN) .

install: build
	mkdir -p $(CPA_PLUGIN_DIR)
	cp $(PLUGIN_BIN) $(CPA_PLUGIN_DIR)/model-auto-router$(PLUGIN_EXT)

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

verify: test race vet build

export-training:
	$(GO) run ./cmd/export-training --input data/model-auto-router --output data/model-auto-router/export
