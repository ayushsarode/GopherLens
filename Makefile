.PHONY: all build test vet fmt self clean

BINARY := bin/gopherlens

all: build

build:
	go build -o $(BINARY) ./cmd/gopherlens

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

self: build
	$(BINARY) scan ./...

clean:
	rm -rf bin