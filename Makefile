# sitectl: build, test, release binaries for the server (linux amd64 / arm64, static).

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

TEST_PHP ?= 8.4

.PHONY: build test vet fmt check linux images-test integration integration-fast clean

build:                ## sitectl for this machine
	go build -trimpath -ldflags "$(LDFLAGS)" -o dist/sitectl ./cmd/sitectl

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal

check: vet test       ## everything that must pass before a commit
	@test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; echo "run: make fmt"; exit 1; }

linux:                ## static binaries for servers
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/sitectl-linux-amd64 ./cmd/sitectl
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/sitectl-linux-arm64 ./cmd/sitectl

images-test:          ## site images for the integration tests, local architecture
	docker build -q -f images/php/Dockerfile --build-arg PHP_VERSION=$(TEST_PHP) -t sitectl-test/sitectl-php:$(TEST_PHP) images
	docker build -q -f images/static/Dockerfile -t sitectl-test/sitectl-static:latest images

integration: images-test  ## real containers: images, compose.yaml, Traefik, MySQL, cron, mail, SFTP, init in Debian
	go test -tags integration -count=1 -timeout 30m ./test/integration

integration-fast: images-test  ## the same without init in Debian (it downloads packages for minutes)
	go test -tags integration -short -count=1 -timeout 20m ./test/integration

clean:
	rm -rf dist
