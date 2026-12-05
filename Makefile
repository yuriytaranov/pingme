.PHONY: all build-web build test dev backup docker-up docker-down clean

BINARY := bin/pingme

all: build

build-web:
	cd web && npm ci && npm run check && npm run build

build: build-web
	go build -trimpath -o $(BINARY) ./cmd/pingme

test:
	cd web && npm run check && npm run build
	go test -race ./...

dev:
	DEV_ALLOW_MOCK_AUTH=true HTTP_ADDR=:8080 DATABASE_PATH=./data/pingme.db go run ./cmd/pingme serve

backup:
	go run ./cmd/pingme backup

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

clean:
	rm -rf bin/ coverage.out
