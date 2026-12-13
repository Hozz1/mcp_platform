SHELL := /bin/sh

# Параметры проекта и окружения
PROJECT_NAME   ?= mcp_platform
COMPOSE_FILE   ?= docker-compose.yml
MCP_NETWORK    ?= mcp_net

POSTGRES_DB    ?= mcp_platform
POSTGRES_USER  ?= mcp_user
POSTGRES_PASSWORD ?= mcp_pass
PLATFORM_PORT  ?= 8080
NGINX_PORT     ?= 8088

# DSN по умолчанию для запуска миграций с хоста или в compose
DATABASE_URL   ?= postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@localhost:5432/$(POSTGRES_DB)?sslmode=disable

# Имена образов, которые dockerdisp поднимает динамически
IMG_SYSINFO    ?= sysinfo:latest
IMG_MCP_NOTES  ?= mcp-notes:latest
IMG_MCP_WEATHER ?= mcp-weather:latest

# Параметры e2e демо-агента
DEMO_IMAGE     ?= $(IMG_MCP_NOTES)
DEMO_CONTAINER ?= mcp-notes-e2e
DEMO_PORT      ?= 8082
DEMO_TAG       ?= e2e-demo
PLATFORM_URL   ?= http://localhost:8088

.PHONY: help up down restart logs ps build-images build-bins test migrate demo demo-platform health db-logs db-tables clean-mcp clean

help:
	@echo "Доступные команды:"
	@echo "  make up            - поднять инфраструктуру и сервисы через docker compose"
	@echo "  make down          - остановить и удалить контейнеры compose"
	@echo "  make restart       - перезапустить сервисы compose"
	@echo "  make logs          - смотреть логи compose (TARGET=platform / nginx / postgres)"
	@echo "  make ps            - статус сервисов compose"
	@echo "  make build-images  - собрать образы sysinfo, mcp-notes, mcp-weather"
	@echo "  make build-bins    - собрать локальные Go-бинарники в ./bin"
	@echo "  make test          - запустить go test ./... и go vet ./..."
	@echo "  make migrate       - прогнать миграции через internal/storage/migrations"
	@echo "  make demo          - запустить standalone e2e-сценарий demo-agent"
	@echo "  make demo-platform - запустить e2e-сценарий demo-agent против живого platform"
	@echo "  make clean         - удалить локальные бинарники ./bin"

# --- Docker Compose ---

up:
	docker compose -p "$(PROJECT_NAME)" -f "$(COMPOSE_FILE)" up -d --build

down:
	docker compose -p "$(PROJECT_NAME)" -f "$(COMPOSE_FILE)" down

migrate:
	go run ./internal/storage/migrations

restart: down up

logs:
	docker compose -p "$(PROJECT_NAME)" -f "$(COMPOSE_FILE)" logs -f --tail=100 $(TARGET)

ps:
	docker compose -p "$(PROJECT_NAME)" -f "$(COMPOSE_FILE)" ps

# --- Сборка образов для dockerdisp и примеров ---

build-images:
	docker build -t "$(IMG_SYSINFO)" ./examples/sysinfo
	docker build -t "$(IMG_MCP_NOTES)" ./examples/mcp-notes
	docker build -t "$(IMG_MCP_WEATHER)" -f ./examples/mcp-weather/Dockerfile .

# --- Локальная разработка на Go ---

build-bins:
	go build -o ./bin/platform ./cmd/platform
	go build -o ./bin/demo-agent ./cmd/demo-agent
	cd ./internal/storage/migrations && go build -o ../../../bin/migrate .

test:
	go vet ./...
	go test -race ./...

# --- E2E Demo Agent ---

demo: build-images
	go run ./cmd/demo-agent \
		-network "$(MCP_NETWORK)" \
		-image "$(DEMO_IMAGE)" \
		-container-name "$(DEMO_CONTAINER)" \
		-port "$(DEMO_PORT)" \
		-notes-tag "$(DEMO_TAG)"

demo-platform: build-images
	go run ./cmd/demo-agent \
		-platform-url "$(PLATFORM_URL)" \
		-network "$(MCP_NETWORK)" \
		-image "$(DEMO_IMAGE)" \
		-container-name "$(DEMO_CONTAINER)" \
		-port "$(DEMO_PORT)" \
		-notes-tag "$(DEMO_TAG)"

clean:
	rm -rf ./bin

	# Порты по умолчанию (если не заданы выше)
PLATFORM_PORT ?= 8080
NGINX_PORT    ?= 8088
POSTGRES_USER ?= mcp_user
POSTGRES_DB   ?= mcp_platform

.PHONY: help up down restart logs ps build-images build-bins test migrate demo demo-platform health db-logs db-tables clean

# ... существующие цели ...

# --- Диагностика и проверка БД ---

health:
	@echo "--- Platform /healthz ($(PLATFORM_PORT)) ---"
	curl -s http://localhost:$(PLATFORM_PORT)/healthz
	@echo ""
	@echo "--- Platform /readyz ($(PLATFORM_PORT)) ---"
	curl -s http://localhost:$(PLATFORM_PORT)/readyz
	@echo ""
	@echo "--- Nginx /healthz ($(NGINX_PORT)) ---"
	curl -s http://localhost:$(NGINX_PORT)/healthz
	@echo ""

db-logs:
	docker compose -p "$(PROJECT_NAME)" -f "$(COMPOSE_FILE)" exec -T postgres \
		psql -U "$(POSTGRES_USER)" -d "$(POSTGRES_DB)" -c \
		"SELECT id, server_name, tool_name, method, status, duration_ms, error_message, created_at FROM call_logs ORDER BY id DESC LIMIT 15;"

db-tables:
	docker compose -p "$(PROJECT_NAME)" -f "$(COMPOSE_FILE)" exec -T postgres \
		psql -U "$(POSTGRES_USER)" -d "$(POSTGRES_DB)" -c "\dt"

clean-mcp:
	@powershell -NoProfile -Command "$$ids = docker ps -aq --filter 'name=mcp-u'; if ($$ids) { docker rm -f $$ids } else { Write-Host 'No mcp-u* containers found.' }"
