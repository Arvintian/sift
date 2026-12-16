# sift - build helpers

BINARY  := sift
CMD     := ./cmd/sift
BUILD_DIR := bin

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || dev)
LDFLAGS := -s -w

.PHONY: all build run tidy fmt vet lint test clean docker

all: lint build

## build: compile the server binary into bin/
build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY) $(CMD)

## run: build and run with the default config
run:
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

## clean: remove build artifacts and local data
clean:
	rm -rf $(BUILD_DIR) data

## docker: build a container image
docker:
	docker build -t $(BINARY):$(VERSION) .