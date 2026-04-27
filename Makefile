.PHONY: build run test tidy certs

build:
	go build -o bin/tiding ./cmd/tiding

run: build
	./bin/tiding -config tiding.yaml

test:
	go test ./...

test-local:
	bash scripts/test-local.sh

tidy:
	go mod tidy

certs:
	bash scripts/gen-certs.sh
