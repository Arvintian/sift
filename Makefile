# sift - build helpers

BINARY  := sift
CMD     := ./cmd/sift
BUILD_DIR := bin

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || dev)
LDFLAGS := -s -w

.PHONY: all build web web-dev run tidy fmt vet lint test clean docker

WEB_DIR  := web
WEB_DIST := internal/server/webdist

all: lint build

## build: build the web UI, embed it, and compile the server binary into bin/
build: web
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY) $(CMD)

## web: build the Vue UI into the server embed directory
web:
	cd $(WEB_DIR) && npm install && npm run build
	rm -rf $(WEB_DIST)
	mkdir -p $(WEB_DIST)
	cp -r $(WEB_DIR)/dist/. $(WEB_DIST)/
	touch $(WEB_DIST)/placeholder.txt

## web-dev: run the Vite dev server (proxies API to a local sift on :8081)
web-dev:
	cd $(WEB_DIR) && npm run dev

## run: build the web UI, then run the server (single go compile via go run)
run: web
	go run $(CMD) -config config.yaml

## tidy: sync go.mod / go.sum
tidy:
	go mod tidy

## fmt: format all Go sources
fmt:
	gofmt -w .

## vet: static analysis
vet:
	go vet ./...

## lint: fmt check + vet (fails on unformatted files)
lint: vet
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "unformatted files:"; echo "$$out"; exit 1; fi

## test: run all tests
test:
	go test ./...

## clean: remove build artifacts (local data/ is kept intentionally)
clean:
	rm -rf $(BUILD_DIR)

## docker: build a container image
docker:
	docker build -t $(BINARY):$(VERSION) .