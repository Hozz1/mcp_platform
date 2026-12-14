//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gavv/httpexpect"
)

func loadDotEnv(paths ...string) {
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			if os.Getenv(k) == "" {
				_ = os.Setenv(k, v)
			}
		}
		return
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func TestPlatformMainUseCases(t *testing.T) {
	loadDotEnv("../.env.e2e", ".env.e2e")

	baseURL := strings.TrimRight(envOr("E2E_PLATFORM_URL", "http://localhost:8080"), "/")
	sysinfoEndpoint := envOr("E2E_SYSINFO_ENDPOINT", "http://sysinfo:8081/mcp")
	notesEndpoint := envOr("E2E_NOTES_ENDPOINT", "http://mcp-notes:8082/mcp")

	e := httpexpect.WithConfig(httpexpect.Config{
		BaseURL: baseURL,
		Client: &http.Client{
			Timeout: 10 * time.Second,
			Transport: &http.Transport{
				Proxy: nil,
			},
		},
		Reporter: httpexpect.NewAssertReporter(t),
	})

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	sysinfoName := "sysinfo-" + suffix
	notesName := "notes-" + suffix

	// 1. Защищённые эндпоинты без токена возвращают 401
	t.Run("unauthorized_requests", func(t *testing.T) {
		e.GET("/servers").Expect().Status(http.StatusUnauthorized)
		e.POST("/keys").WithJSON(map[string]any{"label": "test"}).Expect().Status(http.StatusUnauthorized)
		e.POST("/mcp").WithJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}).
			Expect().Status(http.StatusUnauthorized)
	})

	// 2. Регистрация пользователей
	reg1 := e.POST("/register").
		WithJSON(map[string]any{
			"name":               "e2e-user-1-" + suffix,
			"key_label":          "primary",
			"rate_limit_per_min": 60,
		}).
		Expect().
		Status(http.StatusCreated).
		JSON().Object()

	reg1.Value("user_id").Number().Gt(0)
	reg1.Value("key_prefix").String().Match("^mcp_live_")
	reg1.Value("token").String().Match("^mcp_live_")
	token1 := reg1.Value("token").String().Raw()

	reg2 := e.POST("/register").
		WithJSON(map[string]any{
			"name":      "e2e-user-2-" + suffix,
			"key_label": "primary",
		}).
		Expect().
		Status(http.StatusCreated).
		JSON().Object()
	token2 := reg2.Value("token").String().Raw()

	// Гарантированная очистка серверов после теста
	t.Cleanup(func() {
		_, _ = http.DefaultClient.Do(mustDeleteReq(baseURL+"/servers/"+sysinfoName, token1))
		_, _ = http.DefaultClient.Do(mustDeleteReq(baseURL+"/servers/"+notesName, token1))
	})

	// 3. Добавление серверов, проверка дубликата и изоляции пользователей
	t.Run("servers_crud_and_isolation", func(t *testing.T) {
		srv1 := e.POST("/servers").
			WithHeader("Authorization", "Bearer "+token1).
			WithJSON(map[string]any{
				"name":     sysinfoName,
				"endpoint": sysinfoEndpoint,
			}).
			Expect().
			Status(http.StatusCreated).
			JSON().Object()

		srv1.Value("name").String().Equal(sysinfoName)
		srv1.Value("status").String().Equal("running")

		// Дубликат имени -> 409 Conflict
		e.POST("/servers").
			WithHeader("Authorization", "Bearer "+token1).
			WithJSON(map[string]any{
				"name":     sysinfoName,
				"endpoint": sysinfoEndpoint,
			}).
			Expect().
			Status(http.StatusConflict)

		// Второй сервер (mcp-notes)
		e.POST("/servers").
			WithHeader("Authorization", "Bearer "+token1).
			WithJSON(map[string]any{
				"name":     notesName,
				"endpoint": notesEndpoint,
			}).
			Expect().
			Status(http.StatusCreated)

		// Список серверов у user1 содержит 2 сервера
		e.GET("/servers").
			WithHeader("Authorization", "Bearer "+token1).
			Expect().
			Status(http.StatusOK).
			JSON().Object().
			Value("servers").Array().Length().Equal(2)

		// У user2 список серверов пуст (изоляция)
		e.GET("/servers").
			WithHeader("Authorization", "Bearer "+token2).
			Expect().
			Status(http.StatusOK).
			JSON().Object().
			Value("servers").Array().Empty()
	})

	// 4. Проксирование MCP-запросов и маршрутизация инструментов между серверами
	t.Run("mcp_proxy_and_tool_routing", func(t *testing.T) {
		// initialize
		initObj := e.POST("/mcp").
			WithHeader("Authorization", "Bearer "+token1).
			WithJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"method":  "initialize",
			}).
			Expect().
			Status(http.StatusOK).
			JSON().Object()

		initObj.NotContainsKey("error")
		initObj.Value("result").Object().Value("protocolVersion").String().NotEmpty()

		// tools/list
		listObj := e.POST("/mcp").
			WithHeader("Authorization", "Bearer "+token1).
			WithJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      2,
				"method":  "tools/list",
			}).
			Expect().
			Status(http.StatusOK).
			JSON().Object()

		listObj.NotContainsKey("error")
		listObj.Value("result").Object().Value("tools").Array().NotEmpty()

		// tools/call -> sysinfo (add_numbers)
		addObj := e.POST("/mcp").
			WithHeader("Authorization", "Bearer "+token1).
			WithJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      3,
				"method":  "tools/call",
				"params": map[string]any{
					"name":      "add_numbers",
					"arguments": map[string]any{"a": 7, "b": 8},
				},
			}).
			Expect().
			Status(http.StatusOK).
			JSON().Object()

		addObj.NotContainsKey("error")
		addObj.Value("result").Object().
			Value("content").Array().
			Element(0).Object().
			Value("text").String().Equal("15")

		// tools/call -> mcp-notes (put_note + get_note)
		noteKey := "k-" + suffix
		e.POST("/mcp").
			WithHeader("Authorization", "Bearer "+token1).
			WithJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      4,
				"method":  "tools/call",
				"params": map[string]any{
					"name":      "put_note",
					"arguments": map[string]any{"key": noteKey, "text": "hello httpexpect"},
				},
			}).
			Expect().
			Status(http.StatusOK).
			JSON().Object().
			NotContainsKey("error")

		getObj := e.POST("/mcp").
			WithHeader("Authorization", "Bearer "+token1).
			WithJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      5,
				"method":  "tools/call",
				"params": map[string]any{
					"name":      "get_note",
					"arguments": map[string]any{"key": noteKey},
				},
			}).
			Expect().
			Status(http.StatusOK).
			JSON().Object()

		getObj.NotContainsKey("error")
		getObj.Value("result").Object().
			Value("content").Array().
			Element(0).Object().
			Value("text").String().Contains("hello httpexpect")

		// Неизвестный инструмент -> JSON-RPC -32601
		e.POST("/mcp").
			WithHeader("Authorization", "Bearer "+token1).
			WithJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      6,
				"method":  "tools/call",
				"params": map[string]any{
					"name":      "unknown_tool",
					"arguments": map[string]any{},
				},
			}).
			Expect().
			Status(http.StatusOK).
			JSON().Object().
			Value("error").Object().
			Value("code").Number().Equal(-32601)
	})

	// 5. Выпуск дополнительного API-ключа и проверка rate limit (-32029)
	t.Run("issue_key_and_rate_limit", func(t *testing.T) {
		keyObj := e.POST("/keys").
			WithHeader("Authorization", "Bearer "+token1).
			WithJSON(map[string]any{
				"label":              "limited-key",
				"rate_limit_per_min": 2,
			}).
			Expect().
			Status(http.StatusCreated).
			JSON().Object()

		keyObj.Value("token").String().Match("^mcp_live_")
		limitedToken := keyObj.Value("token").String().Raw()

		// 2 запроса в пределах лимита проходят успешно
		for i := 1; i <= 2; i++ {
			e.POST("/mcp").
				WithHeader("Authorization", "Bearer "+limitedToken).
				WithJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      100 + i,
					"method":  "tools/list",
				}).
				Expect().
				Status(http.StatusOK).
				JSON().Object().
				NotContainsKey("error")
		}

		// 3-й запрос превышает лимит
		rlResp := e.POST("/mcp").
			WithHeader("Authorization", "Bearer "+limitedToken).
			WithJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      103,
				"method":  "tools/list",
			}).
			Expect().
			Status(http.StatusOK)

		rlResp.Header("Retry-After").NotEmpty()
		rlResp.JSON().Object().
			Value("error").Object().
			Value("code").Number().Equal(-32029)
	})

	// 6. Удаление серверов
	t.Run("delete_server", func(t *testing.T) {
		e.DELETE("/servers/{name}", sysinfoName).
			WithHeader("Authorization", "Bearer "+token1).
			Expect().
			Status(http.StatusNoContent)

		// Повторное удаление -> 404
		e.DELETE("/servers/{name}", sysinfoName).
			WithHeader("Authorization", "Bearer "+token1).
			Expect().
			Status(http.StatusNotFound)
	})
}

func mustDeleteReq(url, token string) *http.Request {
	req, _ := http.NewRequest(http.MethodDelete, url, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}
