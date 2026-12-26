VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS = -X github.com/mcisback/montago-headless-video-editor/internal/engine.Version=$(VERSION)

.PHONY: build install test race fuzz lint example
build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/montago ./cmd/montago
install:
	go install -trimpath -ldflags "$(LDFLAGS)" ./cmd/montago
test:
	go test -timeout 5m -parallel 4 ./...
race:
	go test -timeout 10m -race -parallel 4 ./...
fuzz:
	go test ./internal/project -run '^$$' -fuzz FuzzDecode -fuzztime 200000x
	go test ./internal/rational -run '^$$' -fuzz FuzzParseFrames -fuzztime 1000000x
	go test ./internal/captions -run '^$$' -fuzz FuzzParse -fuzztime 300000x
	go test ./internal/color -run '^$$' -fuzz FuzzParseCube -fuzztime 300000x
lint:
	test -z "$$(gofmt -l .)"
	go vet ./...
example: build
	sh examples/quickstart/run.sh
