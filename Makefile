.PHONY: install dev-web dev-server migrate backup seed-demo seed-initial-data format test test-race test-e2e test-e2e-smoke typecheck build build-linux verify verify-release verify-full

VERSION ?= dev
TARGET_GOOS ?= linux
TARGET_GOARCH ?= amd64
GOCACHE ?= $(CURDIR)/.gocache
COREPACK_HOME ?= $(CURDIR)/.build-corepack
export GOCACHE COREPACK_HOME
LOCAL_DATABASE_DSN := file:$(CURDIR)/bin/lure.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate
LOCAL_BACKUP_DIR := $(CURDIR)/bin/data/backups

install:
	pnpm install --frozen-lockfile
	cd apps/server && go mod download

dev-web:
	pnpm dev:web

dev-server:
	mkdir -p bin && cd apps/server && set -a && { [ ! -f .env ] || . ./.env; } && set +a && DATABASE_DSN='$(LOCAL_DATABASE_DSN)' DATABASE_BACKUP_DIR='$(LOCAL_BACKUP_DIR)' go run ./cmd/api

migrate:
	mkdir -p bin && cd apps/server && set -a && { [ ! -f .env ] || . ./.env; } && set +a && DATABASE_DSN='$(LOCAL_DATABASE_DSN)' DATABASE_BACKUP_DIR='$(LOCAL_BACKUP_DIR)' go run ./cmd/api migrate

backup:
	mkdir -p bin && cd apps/server && set -a && { [ ! -f .env ] || . ./.env; } && set +a && DATABASE_DSN='$(LOCAL_DATABASE_DSN)' DATABASE_BACKUP_DIR='$(LOCAL_BACKUP_DIR)' go run ./cmd/api backup

seed-demo:
	mkdir -p bin && cd apps/server && set -a && { [ ! -f .env ] || . ./.env; } && set +a && DATABASE_DSN='$(LOCAL_DATABASE_DSN)' DATABASE_BACKUP_DIR='$(LOCAL_BACKUP_DIR)' go run ./cmd/api seed-demo

seed-initial-data:
	mkdir -p bin && cd apps/server && set -a && { [ ! -f .env ] || . ./.env; } && set +a && DATABASE_DSN='$(LOCAL_DATABASE_DSN)' DATABASE_BACKUP_DIR='$(LOCAL_BACKUP_DIR)' go run ./cmd/api seed-initial-data

format:
	cd apps/server && gofmt -w $$(find . -name '*.go' -type f)

test:
	cd apps/server && go test -p 1 ./...

test-race:
	cd apps/server && go test -p 1 -race ./...

test-e2e:
	pnpm test:e2e

test-e2e-smoke:
	pnpm test:e2e:smoke

typecheck:
	pnpm typecheck:web

# The release contains the frontend and backend in one Go executable. SQLite
# remains runtime data and is created beside the executable on first start.
build:
	VERSION=$(VERSION) GOOS=$(TARGET_GOOS) GOARCH=$(TARGET_GOARCH) node scripts/build-release.mjs

build-linux: build

verify: typecheck test
	pnpm lint:web
	cd apps/server && go vet ./...

verify-release: verify build

verify-full: verify test-e2e
