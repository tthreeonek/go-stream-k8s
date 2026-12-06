GO ?= go
IMAGE ?= go-stream-k8s:local

.PHONY: test build run generate bench docker-build compose-up

test:
	$(GO) test ./...

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags='-s -w' ./cmd/stream

run:
	$(GO) run ./cmd/stream

generate:
	$(GO) run ./cmd/generate-data -count 100 -anomaly-every 10

bench:
	$(GO) run ./bench -url http://127.0.0.1:8080/metrics -method POST -rps 1000 -seconds 30

docker-build:
	docker build -t $(IMAGE) .

compose-up:
	docker compose up --build
