VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

build:
	go build -trimpath -tags goolm -ldflags "-s -w -X main.version=$(VERSION)" -o only-signal ./cmd/only-signal

test:
	go vet -tags goolm ./...
	go test -race -tags goolm ./...
	go test -tags goolm -run Overtaken ./internal/app # can't run with -race

# The finished program, through a whole first setup. Contacts nobody. Linux only.
smoke: build
	python3 scripts/smoke.py ./only-signal

install: build
	./scripts/install.sh

.PHONY: build test smoke install
