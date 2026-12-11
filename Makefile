# Everyday tasks. The console targets need Docker; nothing else does.

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: all server agent test test-go test-core switch wiiu android panel clean

all: server agent

server:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/crossaver-server ./cmd/crossaver-server

# The macOS menu-bar icon needs cgo; everywhere else the agent is pure Go.
AGENT_CGO := $(if $(filter Darwin,$(shell uname -s)),1,0)

agent:
	CGO_ENABLED=$(AGENT_CGO) go build -trimpath -ldflags "$(LDFLAGS)" -o bin/crossaver ./cmd/crossaver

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
	docker build -q -t crossaver-wiiu-build console/wiiu
	docker run --rm -u $$(id -u):$$(id -g) -v "$(CURDIR)":/src crossaver-wiiu-build make

android:
	docker build -t crossaver-android-build android
	docker run --rm --network=host -e VERSION="$(VERSION)" -e HOST_UID=$$(id -u) -e HOST_GID=$$(id -g) \
		-v crossaver-android-gradle:/root/.gradle \
		-v crossaver-android-home:/root/.android \
		-v crossaver-android-gocache:/root/.cache/go-build \
		-v crossaver-android-gomod:/go/pkg/mod \
		-v "$(CURDIR)":/src -w /src \
		crossaver-android-build ./android/build-apk.sh "$(VERSION)" android

# Regenerate the panel's Go code after editing panel.templ.
panel:
	templ generate ./internal/server

clean:
	rm -rf bin console/core/build console/switch/build console/wiiu/build android/app/build android/app/libs/crossaver-core* android/crossaver.apk
