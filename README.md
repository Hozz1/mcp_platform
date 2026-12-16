# MCP Platform

MCP Platform — HTTP-платформа на Go для регистрации пользователей, управления API-ключами и подключения MCP-серверов.

## Возможности

- Регистрация пользователя и выпуск API-ключа.
- Выпуск дополнительных API-ключей с лимитом запросов и сроком действия.
- Регистрация MCP-сервера по Docker-образу или готовому HTTP endpoint.
- Запуск Docker-контейнеров MCP-серверов через Docker Engine API.
- Получение списка подключённых серверов и удаление записи сервера.
- Проксирование MCP/JSON-RPC-запросов через `POST /mcp`.
- Поиск инструмента по имени через `tools/list` и маршрутизация `tools/call`.
- Ограничение частоты запросов на уровне API-ключа.
- Запись истории вызовов и получение её через `GET /logs`.

Клиент обращается к HTTP API платформы. HTTP-обработчики проверяют входные данные и передают работу сервисному слою. Сервисы используют репозитории для PostgreSQL, кэш для часто используемых данных и Docker Dispatcher для запуска контейнеров. Для MCP-запросов отдельный Proxy проверяет Bearer-токен, применяет rate limit, выбирает endpoint нужного MCP-сервера, пересылает JSON-RPC-запрос и сохраняет результат в `call_logs`.

## Структура репозитория

cmd/
  platform/          # точка входа HTTP-платформы
  demo-agent/        # демонстрационный клиент
domain/               # доменные сущности и ошибки
internal/
  authlimit/          # Bearer middleware и rate limiter
  cache/              # in-memory кэш ключей, серверов и маршрутов
  dockerdisp/         # управление Docker-контейнерами
  handlers/           # HTTP handlers
  mcpproxy/           # MCP/JSON-RPC proxy
  repositories/       # PostgreSQL-запросы
  services/           # бизнес-логика
  storage/            # подключение к PostgreSQL и миграции
examples/             # примеры MCP-серверов
deploy/nginx/         # конфигурация Nginx
docker-compose.yml
Dockerfile
Makefile


## Запуск через Docker Compose

1. Создайте `.env` на основе `.env.example`.
2. Убедитесь, что Docker Engine и Docker Compose запущены.
3. Из корня репозитория выполните:

```bash
docker compose up -d --build
```

Compose поднимает PostgreSQL, примеры MCP-серверов `sysinfo` и `mcp-notes`, одноразовый сервис миграций, платформу и Nginx.

Проверить состояние:

```bash
docker compose ps
docker compose logs -f platform
```

Проверки:

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
curl http://localhost:8088/healthz
```

- `healthz` проверяет, что HTTP-процесс отвечает.
- `readyz` дополнительно проверяет соединение с PostgreSQL.
- Nginx опубликован на порту `8088`, платформа — на `8080` (значения можно менять через `.env`).

Остановка:

```bash
docker compose down
```

Для сохранения данных PostgreSQL не удаляйте volume `pg_data`. Команда `docker compose down -v` удалит и volume с данными.

## Быстрый сценарий работы API

### 1. Зарегистрировать пользователя

```bash
curl -i -X POST http://localhost:8080/register \
  -H "Content-Type: application/json" \
  -d '{"name":"alice","key_label":"main","rate_limit_per_min":60}'
```

В ответе `201 Created` вернётся `token`.

### 2. Добавить MCP-сервер

Пример подключения уже доступного endpoint:

```bash
curl -i -X POST http://localhost:8080/servers \
  -H "Authorization: Bearer <TOKEN>" \
  -H "Content-Type: application/json" \
  -d '{"name":"sysinfo","endpoint":"http://sysinfo:8081/mcp"}'
```

Либо можно передать `image` и `env`, чтобы платформа создала контейнер из Docker-образа.

### 3. Посмотреть серверы и историю

```bash
curl -i http://localhost:8080/servers \
  -H "Authorization: Bearer <TOKEN>"

curl -i "http://localhost:8080/logs?limit=20" \
  -H "Authorization: Bearer <TOKEN>"
```

### 4. Отправить MCP JSON-RPC запрос

```bash
curl -i -X POST http://localhost:8080/mcp \
  -H "Authorization: Bearer <TOKEN>" \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

Пример вызова инструмента:

```json
{
  "jsonrpc": "2.0",
  "id": 2,
  "method": "tools/call",
  "params": {
    "name": "tool_name",
    "arguments": {}
  }
}
```

Фактические имена инструментов зависят от подключённых MCP-серверов.

## Конфигурация

Основные переменные окружения:

PLATFORM_PORT — HTTP-порт платформы, по умолчанию 8080.

DATABASE_URL — строка подключения к PostgreSQL (DSN), значение из .env.example.

MCP_NETWORK — Docker-сеть MCP-контейнеров, по умолчанию mcp_net.

POSTGRES_DB — имя базы данных, по умолчанию mcp_platform.

POSTGRES_USER — пользователь PostgreSQL, по умолчанию mcp_user.

POSTGRES_PASSWORD — пароль PostgreSQL, по умолчанию mcp_pass.

SYSINFO_PORT — порт MCP-сервера sysinfo внутри Docker-сети, по умолчанию 8081.

MCP_NOTES_PORT — порт MCP-сервера mcp-notes внутри Docker-сети, по умолчанию 8082.
