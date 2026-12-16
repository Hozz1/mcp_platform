# UML и sequence-диаграммы

Диаграммы показывают основные компоненты MCP Platform и взаимодействие между ними. Они написаны на Mermaid и отображаются в GitHub Markdown preview.

## 1. Компоненты приложения

```
    Client[API Client]
    Nginx[Nginx]
    Platform[Go Platform]
    Handlers[HTTP Handlers]
    Proxy[MCP Proxy]
    Services[Services]
    Repos[Repositories]
    Cache[(Cache)]
    DB[(PostgreSQL)]
    Docker[Docker Dispatcher]
    Engine[Docker Engine]
    MCP[MCP Servers]

    Client --> Nginx --> Platform
    Platform --> Handlers
    Platform --> Proxy
    Handlers --> Services
    Services --> Repos --> DB
    Services --> Cache
    Services --> Docker --> Engine
    Proxy --> Services
    Proxy --> Cache
    Proxy --> Repos
    Proxy --> MCP
    Engine --> MCP
```

## 2. Регистрация пользователя

Клиент отправляет запрос `POST /register`. Система создаёт пользователя, генерирует API-ключ и сохраняет его хеш в базе данных. В ответ клиент получает токен.

```mermaid
sequenceDiagram
    participant C as Client
    participant H as AuthHandler
    participant S as AuthService
    participant DB as PostgreSQL

    C->>H: POST /register
    H->>S: Register(...)
    S->>DB: Create user
    DB-->>S: User
    S->>S: Generate API token and hash
    S->>DB: Save API key hash
    DB-->>S: API key
    S-->>H: Registration result
    H-->>C: 201 Created + token
```

## 3. Получение истории вызовов

При запросе `GET /logs` система проверяет Bearer-токен, получает пользователя и возвращает его историю вызовов из PostgreSQL.

```mermaid
sequenceDiagram
    participant C as Client
    participant MW as AuthMiddleware
    participant H as CallLogsHandler
    participant DB as PostgreSQL

    C->>MW: GET /logs + Bearer token
    MW->>MW: Validate API key
    MW->>H: Authorized request
    H->>DB: Get recent call logs
    DB-->>H: Call logs
    H-->>C: 200 OK + logs
```

## 4. Создание MCP-сервера

Клиент отправляет запрос `POST /servers`. После проверки доступа и данных платформа сохраняет сервер и, если указан Docker image, запускает контейнер.

```mermaid
sequenceDiagram
    participant C as Client
    participant MW as AuthMiddleware
    participant H as ServersHandler
    participant S as MCPServersService
    participant DB as PostgreSQL
    participant D as Docker Dispatcher
    participant E as Docker Engine

    C->>MW: POST /servers + Bearer
    MW->>H: Authorized request
    H->>S: CreateServer(...)
    S->>DB: Save server
    DB-->>S: Server
    opt Docker image specified
        S->>D: RunContainer(...)
        D->>E: Create and start container
        E-->>D: Container info
        D-->>S: Container ID and endpoint
        S->>DB: Update server
    end
    S-->>H: Created server
    H-->>C: 201 Created
```

## 5. Вызов MCP-инструмента

Клиент отправляет `tools/call` на `POST /mcp`. Proxy проверяет ключ и лимит запросов, находит сервер с нужным инструментом, пересылает запрос и сохраняет результат в истории.

```mermaid
sequenceDiagram
    participant C as MCP Client
    participant P as MCP Proxy
    participant Cache as Cache
    participant MCP as MCP Server
    participant DB as PostgreSQL

    C->>P: POST /mcp + Bearer + tools/call
    P->>P: Validate token and rate limit
    P->>Cache: Find tool route
    alt Route not cached
        P->>MCP: tools/list
        MCP-->>P: Available tools
        P->>Cache: Save routes
    else Route cached
        Cache-->>P: Endpoint
    end
    P->>MCP: Forward tools/call
    MCP-->>P: JSON-RPC response
    P->>DB: Save call log
    P-->>C: Response
```

## 6. История вызовов

Для анализа запросов используется таблица `call_logs`. В ней хранятся:
- пользователь и API-ключ;
- MCP-сервер и имя инструмента;
- JSON-RPC метод;
- статус и описание ошибки;
- длительность запроса и время создания записи.

Nginx access log содержит информацию об HTTP-запросах, а `call_logs` — историю обработки MCP-запросов внутри платформы.

## 7. Ограничения

Диаграммы показывают текущую реализацию приложения. Они не описывают все внутренние проверки и обработку ошибок.