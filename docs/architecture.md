Архитектура MCP Platform

1. Назначение

MCP Platform предоставляет единый HTTP-вход для клиентов MCP. Платформа управляет пользователями, API-ключами и MCP-серверами, а MCP-запросы перенаправляет на нужные серверы.

2. Основные компоненты

Platform (cmd/platform) — запускает приложение, настраивает зависимости и HTTP-маршруты.

Domain (domain) — содержит основные сущности: User, APIKey, MCPServer и CallLog.

Handlers (internal/handlers) — обрабатывают HTTP-запросы, проверяют данные и формируют ответы.

Services (internal/services) — реализуют основную бизнес-логику: регистрацию, создание ключей и управление серверами.

Repositories (internal/repositories) — выполняют запросы к PostgreSQL.

Storage (internal/storage) — отвечает за подключение к базе данных и миграции.

Auth middleware (internal/authlimit) — проверяет Bearer-токены.

Cache (internal/cache) — временно хранит ключи, серверы и маршруты инструментов.

MCP Proxy (internal/mcpproxy) — проверяет доступ, обрабатывает JSON-RPC и перенаправляет запросы.

Docker Dispatcher (internal/dockerdisp) — управляет запуском и остановкой Docker-контейнеров.

Nginx (deploy/nginx) — принимает внешние запросы и передаёт их платформе.

Examples (examples) — содержит примеры MCP-серверов и demo agent.

3. Как проходит запрос

Обычные HTTP-запросы обрабатываются через Handlers, которые обращаются к Services и Repositories.

Запросы POST /mcp обрабатывает MCP Proxy. Он проверяет API-ключ, ограничивает частоту запросов, находит нужный MCP-сервер и передаёт ему JSON-RPC запрос. Результат сохраняется в истории вызовов.

4. Docker Compose

В Docker Compose запускаются:

PostgreSQL — хранение данных;

Platform — основное Go-приложение;

Nginx — reverse proxy;

примеры MCP-серверов sysinfo и mcp-notes;

migrate — выполнение миграций базы данных.

Сервисы работают в общей Docker-сети mcp_net. Данные PostgreSQL сохраняются в volume pg_data.

5. Конфигурация

Основные переменные окружения:

DATABASE_URL — адрес подключения к PostgreSQL;

PORT — порт HTTP-сервера;

MCP_NETWORK — Docker-сеть для MCP-контейнеров.

Для настройки используется .env, а .env.example содержит пример конфигурации.

6. Текущие ограничения

Кэш и rate limiter хранят данные в памяти одного процесса.

В MCP Proxy учитывается лимит API-ключа, а не лимит отдельного MCP-сервера.

Удаление сервера из базы данных не останавливает его Docker-контейнер.

Динамические контейнеры доступны внутри Docker-сети, но не публикуют порты на host.

mcp-weather есть среди примеров, но не запускается через текущий Docker Compose.

7. Проверка состояния

GET /healthz — проверяет, отвечает ли приложение.

GET /readyz — проверяет подключение к PostgreSQL.