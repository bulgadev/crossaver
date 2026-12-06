# Everyday tasks. The console targets need Docker; nothing else does.

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: all server agent test test-go test-core switch wiiu panel clean

all: server agent

server:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/transaver-server ./cmd/transaver-server

# The macOS menu-bar icon needs cgo; everywhere else the agent is pure Go.
AGENT_CGO := $(if $(filter Darwin,$(shell uname -s)),1,0)

agent:
	CGO_ENABLED=$(AGENT_CGO) go build -trimpath -ldflags "$(LDFLAGS)" -o bin/transaver ./cmd/transaver

test: test-go test-core

test-go:
	go vet ./...
	go test ./...

# Native build of the console engine with sanitizers, then its tests and
# the Go/C++ interop test.
test-core:
	cmake -S console/core -B console/core/build
	cmake --build console/core/build -j
	cd console/core/build && ctest --output-on-failure

switch:
	docker run --rm -u $$(id -u):$$(id -g) -v "$(CURDIR)":/src -w /src/console/switch devkitpro/devkita64 make

wiiu:
	docker build -q -t transaver-wiiu-build console/wiiu
	docker run --rm -u $$(id -u):$$(id -g) -v "$(CURDIR)":/src transaver-wiiu-build make

# Regenerate the panel's Go code after editing panel.templ.
panel:
	templ generate ./internal/server

clean:
	rm -rf bin console/core/build console/switch/build console/wiiu/build
