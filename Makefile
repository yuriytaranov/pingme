-include .deploy.env

.PHONY: all build-web build build-linux render-deploy deploy test dev backup docker-up docker-down clean

BINARY := bin/pingme
LINUX_BINARY := bin/pingme-linux-amd64

DEPLOY_HOST ?=
DEPLOY_DOMAIN ?=
DEPLOY_BIN ?=
DEPLOY_WORKDIR ?=
DEPLOY_ENV_FILE ?=
DEPLOY_SERVICE ?= pingme.service

all: build

build-web:
	cd web && npm ci && npm run check && npm run build

build: build-web
	go build -trimpath -o $(BINARY) ./cmd/pingme

build-linux: build-web
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(LINUX_BINARY) ./cmd/pingme

render-deploy:
	@test -n "$(DEPLOY_DOMAIN)" || (echo "Error: set DEPLOY_DOMAIN in .deploy.env" && exit 1)
	@test -n "$(DEPLOY_BIN)" || (echo "Error: set DEPLOY_BIN in .deploy.env" && exit 1)
	@test -n "$(DEPLOY_WORKDIR)" || (echo "Error: set DEPLOY_WORKDIR in .deploy.env" && exit 1)
	@test -n "$(DEPLOY_ENV_FILE)" || (echo "Error: set DEPLOY_ENV_FILE in .deploy.env" && exit 1)
	@mkdir -p deploy/local
	@sed -e "s|{{DEPLOY_DOMAIN}}|$(DEPLOY_DOMAIN)|g" \
		deploy/pingme.nginx.conf > deploy/local/pingme.nginx.conf
	@sed -e "s|{{DEPLOY_BIN}}|$(DEPLOY_BIN)|g" \
		-e "s|{{DEPLOY_WORKDIR}}|$(DEPLOY_WORKDIR)|g" \
		-e "s|{{DEPLOY_ENV_FILE}}|$(DEPLOY_ENV_FILE)|g" \
		deploy/pingme.service > deploy/local/pingme.service
	@echo "Rendered configs into deploy/local/ (gitignored)"

deploy: build-linux
	@test -n "$(DEPLOY_HOST)" || (echo "Error: set DEPLOY_HOST in .deploy.env" && exit 1)
	@test -n "$(DEPLOY_BIN)" || (echo "Error: set DEPLOY_BIN in .deploy.env" && exit 1)
	scp $(LINUX_BINARY) $(DEPLOY_HOST):$(DEPLOY_BIN).new
	ssh $(DEPLOY_HOST) 'chown root:root $(DEPLOY_BIN).new && chmod 755 $(DEPLOY_BIN).new && mv $(DEPLOY_BIN).new $(DEPLOY_BIN) && systemctl restart $(DEPLOY_SERVICE) && systemctl status $(DEPLOY_SERVICE) --no-pager'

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
