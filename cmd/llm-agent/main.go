package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type mcpToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolsListRPCResp struct {
	Result struct {
		Tools []mcpToolDef `json:"tools"`
	} `json:"result"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type mcpContentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpToolCallResult struct {
	Content []mcpContentItem `json:"content"`
	IsError bool             `json:"isError,omitempty"`
}

type toolsCallRPCResp struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type ollamaTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

type ollamaToolCall struct {
	Function struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	} `json:"function"`
}

type ollamaMessage struct {
	Role      string           `json:"role"`
	Content   string           `json:"content"`
	ToolCalls []ollamaToolCall `json:"tool_calls,omitempty"`
}

type ollamaChatReq struct {
	Model    string          `json:"model"`
	Messages []ollamaMessage `json:"messages"`
	Tools    []ollamaTool    `json:"tools,omitempty"`
	Stream   bool            `json:"stream"`
	Think    bool            `json:"think"`
}

type ollamaChatResp struct {
	Message ollamaMessage `json:"message"`
	Error   string        `json:"error,omitempty"`
}

type serverSpec struct {
	Name  string
	Image string
	Port  int
	Env   map[string]string
}

type agentConfig struct {
	PlatformURL   string
	APIKey        string
	ServersCSV    string
	NotesTag      string
	DefaultCity   string
	ReuseExisting bool
	NoCleanup     bool
	OllamaURL     string
	Model         string
	MaxToolRounds int
}

func main() {
	cfg := agentConfig{}
	flag.StringVar(&cfg.PlatformURL, "platform-url", "http://localhost:8088", "Platform base URL (via Nginx)")
	flag.StringVar(&cfg.APIKey, "api-key", "", "Bearer API key (optional; registers automatically if empty)")
	flag.StringVar(&cfg.ServersCSV, "servers", "mcp-notes:latest,sysinfo:latest,mcp-weather:latest", "Comma-separated MCP server images to enable")
	flag.StringVar(&cfg.NotesTag, "notes-tag", "qwen-agent", "NOTES_TAG env var for mcp-notes")
	flag.StringVar(&cfg.DefaultCity, "default-city", "Moscow", "DEFAULT_CITY env var for mcp-weather")
	flag.BoolVar(&cfg.ReuseExisting, "reuse-existing", false, "Reuse existing servers if already registered for user")
	flag.BoolVar(&cfg.NoCleanup, "no-cleanup", false, "Do not delete created servers on exit")
	flag.StringVar(&cfg.OllamaURL, "ollama-url", "http://localhost:11434", "Local Ollama base URL")
	flag.StringVar(&cfg.Model, "model", "qwen3.5:4b", "Local Ollama model name")
	flag.IntVar(&cfg.MaxToolRounds, "max-rounds", 8, "Max tool call iterations per user turn")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	platformClient := &http.Client{Timeout: 25 * time.Second}
	ollamaClient := &http.Client{Timeout: 120 * time.Second}

	apiKey := strings.TrimSpace(cfg.APIKey)
	if apiKey == "" {
		var err error
		apiKey, err = registerAgent(ctx, platformClient, cfg.PlatformURL)
		if err != nil {
			log.Fatalf("register failed: %v", err)
		}
		fmt.Println("[agent] registered new user and key")
	}

	specs := buildServerSpecs(cfg)
	existingNames := map[string]bool{}
	if cfg.ReuseExisting {
		existing, err := listServers(ctx, platformClient, cfg.PlatformURL, apiKey)
		if err != nil {
			log.Printf("[agent] list servers warning: %v", err)
		} else {
			for _, name := range existing {
				existingNames[name] = true
			}
		}
	}

	var createdServers []string
	for _, spec := range specs {
		if cfg.ReuseExisting && existingNames[spec.Name] {
			fmt.Printf("[agent] reusing existing server %q\n", spec.Name)
			continue
		}
		if err := createServer(ctx, platformClient, cfg.PlatformURL, apiKey, spec); err != nil {
			log.Printf("[agent] warning: failed to start %q (%s): %v", spec.Name, spec.Image, err)
			continue
		}
		createdServers = append(createdServers, spec.Name)
		fmt.Printf("[agent] MCP server %q (%s) started\n", spec.Name, spec.Image)
	}

	if !cfg.NoCleanup && len(createdServers) > 0 {
		defer func() {
			cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			for i := len(createdServers) - 1; i >= 0; i-- {
				name := createdServers[i]
				if delErr := deleteServer(cleanCtx, platformClient, cfg.PlatformURL, apiKey, name); delErr != nil {
					log.Printf("[agent] cleanup warning for %q: %v", name, delErr)
				} else {
					fmt.Printf("\n[agent] cleaned up server %q", name)
				}
			}
			fmt.Println()
		}()
	}

	var mcpTools []mcpToolDef
	var fetchErr error
	for attempt := 1; attempt <= 5; attempt++ {
		time.Sleep(500 * time.Millisecond)
		_ = callMCP(ctx, platformClient, cfg.PlatformURL+"/mcp", apiKey, rpcRequest{
			JSONRPC: "2.0",
			ID:      1,
			Method:  "initialize",
		})
		mcpTools, fetchErr = fetchMCPTools(ctx, platformClient, cfg.PlatformURL+"/mcp", apiKey)
		if fetchErr == nil && len(mcpTools) >= 5 {
			break
		}
	}
	if len(mcpTools) == 0 && fetchErr != nil {
		log.Fatalf("tools/list failed: %v", fetchErr)
	}

	ollamaTools := toOllamaTools(mcpTools)
	fmt.Printf("[agent] loaded %d MCP tools for %s\n", len(ollamaTools), cfg.Model)
	fmt.Println("Введите запрос (или 'exit' / 'quit' для выхода):")

	messages := []ollamaMessage{
		{
			Role: "system",
			Content: "Ты полезный ассистент. У тебя есть доступ к MCP-инструментам (заметки, системное время/математика, погода). " +
				"Всегда вызывай подходящие инструменты вместо догадок, если задача требует актуальных данных, вычислений или работы с заметками. " +
				"Отвечай кратко, точно и на русском языке.",
		},
	}

	scanner := bufio.NewScanner(os.Stdin)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		fmt.Print("\nвы> ")
		if !scanner.Scan() {
			return
		}
		input := strings.TrimSpace(scanner.Text())
		if input == "" {
			continue
		}
		if input == "exit" || input == "quit" {
			return
		}

		messages = append(messages, ollamaMessage{
			Role:    "user",
			Content: input,
		})

		reply, updatedHistory, err := runTurn(ctx, ollamaClient, platformClient, cfg, apiKey, messages, ollamaTools)
		if err != nil {
			fmt.Printf("[error] %v\n", err)
			continue
		}
		messages = updatedHistory
		fmt.Printf("\nагент> %s\n", reply)
	}
}

func buildServerSpecs(cfg agentConfig) []serverSpec {
	parts := strings.Split(cfg.ServersCSV, ",")
	specs := make([]serverSpec, 0, len(parts))
	seen := map[string]bool{}

	for _, raw := range parts {
		img := strings.TrimSpace(raw)
		if img == "" {
			continue
		}
		base := img
		if idx := strings.IndexByte(base, ':'); idx >= 0 {
			base = base[:idx]
		}
		base = strings.ReplaceAll(base, "/", "-")
		base = strings.ReplaceAll(base, ".", "-")
		if base == "" || seen[base] {
			continue
		}
		seen[base] = true

		switch base {
		case "mcp-notes":
			specs = append(specs, serverSpec{
				Name:  "agent-notes",
				Image: img,
				Port:  8082,
				Env: map[string]string{
					"PORT":      "8082",
					"NOTES_TAG": cfg.NotesTag,
				},
			})
		case "sysinfo":
			specs = append(specs, serverSpec{
				Name:  "agent-sysinfo",
				Image: img,
				Port:  8081,
				Env: map[string]string{
					"PORT": "8081",
				},
			})
		case "mcp-weather":
			specs = append(specs, serverSpec{
				Name:  "agent-weather",
				Image: img,
				Port:  8083,
				Env: map[string]string{
					"PORT":         "8083",
					"DEFAULT_CITY": cfg.DefaultCity,
				},
			})
		default:
			specs = append(specs, serverSpec{
				Name:  "agent-" + base,
				Image: img,
				Port:  8080,
				Env:   map[string]string{"PORT": "8080"},
			})
		}
	}
	return specs
}

func runTurn(
	ctx context.Context,
	ollamaClient *http.Client,
	platformClient *http.Client,
	cfg agentConfig,
	apiKey string,
	history []ollamaMessage,
	tools []ollamaTool,
) (string, []ollamaMessage, error) {
	rpcID := 10
	for round := 0; round < cfg.MaxToolRounds; round++ {
		chatResp, err := askOllama(ctx, ollamaClient, cfg.OllamaURL, cfg.Model, history, tools)
		if err != nil {
			return "", history, err
		}

		history = append(history, chatResp.Message)

		if len(chatResp.Message.ToolCalls) == 0 {
			return strings.TrimSpace(chatResp.Message.Content), history, nil
		}

		for _, tc := range chatResp.Message.ToolCalls {
			rpcID++
			toolName := tc.Function.Name
			args := tc.Function.Arguments
			if args == nil {
				args = map[string]any{}
			}

			fmt.Printf("  [tool -> %s] args=%v\n", toolName, args)

			toolContent, callErr := callMCPTool(ctx, platformClient, cfg.PlatformURL+"/mcp", apiKey, rpcID, toolName, args)
			if callErr != nil {
				fmt.Printf("  [tool error] %v\n", callErr)
				toolContent = fmt.Sprintf(`{"error": %q}`, callErr.Error())
			}

			history = append(history, ollamaMessage{
				Role:    "tool",
				Content: toolContent,
			})
		}
	}

	return "", history, fmt.Errorf("reached max tool rounds (%d) without final answer", cfg.MaxToolRounds)
}

func registerAgent(ctx context.Context, hc *http.Client, baseURL string) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"name":      "qwen-cli-agent",
		"key_label": "local-qwen",
	})
	respBytes, err := doJSON(ctx, hc, http.MethodPost, baseURL+"/register", "", body)
	if err != nil {
		return "", err
	}
	var parsed map[string]any
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", err
	}
	tok, _ := parsed["token"].(string)
	if strings.TrimSpace(tok) == "" {
		return "", fmt.Errorf("token missing in register response: %s", string(respBytes))
	}
	return tok, nil
}

func listServers(ctx context.Context, hc *http.Client, baseURL, apiKey string) ([]string, error) {
	respBytes, err := doJSON(ctx, hc, http.MethodGet, baseURL+"/servers", apiKey, nil)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Servers []struct {
			Name string `json:"name"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(parsed.Servers))
	for _, s := range parsed.Servers {
		if strings.TrimSpace(s.Name) != "" {
			names = append(names, s.Name)
		}
	}
	return names, nil
}

func createServer(ctx context.Context, hc *http.Client, baseURL, apiKey string, spec serverSpec) error {
	payload, _ := json.Marshal(map[string]any{
		"name":  spec.Name,
		"image": spec.Image,
		"env":   spec.Env,
	})
	_, err := doJSON(ctx, hc, http.MethodPost, baseURL+"/servers", apiKey, payload)
	return err
}

func deleteServer(ctx context.Context, hc *http.Client, baseURL, apiKey, name string) error {
	_, err := doJSON(ctx, hc, http.MethodDelete, baseURL+"/servers/"+name, apiKey, nil)
	return err
}

func callMCP(ctx context.Context, hc *http.Client, mcpURL, apiKey string, req rpcRequest) error {
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}
	_, err = doJSON(ctx, hc, http.MethodPost, mcpURL, apiKey, raw)
	return err
}

func fetchMCPTools(ctx context.Context, hc *http.Client, mcpURL, apiKey string) ([]mcpToolDef, error) {
	raw, err := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      2,
		Method:  "tools/list",
	})
	if err != nil {
		return nil, err
	}
	respBytes, err := doJSON(ctx, hc, http.MethodPost, mcpURL, apiKey, raw)
	if err != nil {
		return nil, err
	}
	var parsed toolsListRPCResp
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, err
	}
	if parsed.Error != nil {
		return nil, fmt.Errorf("mcp tools/list error %d: %s", parsed.Error.Code, parsed.Error.Message)
	}
	return parsed.Result.Tools, nil
}

func callMCPTool(ctx context.Context, hc *http.Client, mcpURL, apiKey string, id int, name string, args map[string]any) (string, error) {
	raw, err := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  "tools/call",
		Params: map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	if err != nil {
		return "", err
	}
	respBytes, err := doJSON(ctx, hc, http.MethodPost, mcpURL, apiKey, raw)
	if err != nil {
		return "", err
	}
	var parsed toolsCallRPCResp
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", err
	}
	if parsed.Error != nil {
		return "", fmt.Errorf("mcp rpc error %d: %s", parsed.Error.Code, parsed.Error.Message)
	}

	var resObj mcpToolCallResult
	if err := json.Unmarshal(parsed.Result, &resObj); err == nil && resObj.IsError {
		var texts []string
		for _, c := range resObj.Content {
			if c.Text != "" {
				texts = append(texts, c.Text)
			}
		}
		errMsg := strings.Join(texts, "; ")
		if errMsg == "" {
			errMsg = string(parsed.Result)
		}
		return "", fmt.Errorf("tool %s reported error: %s", name, errMsg)
	}

	return string(parsed.Result), nil
}

func toOllamaTools(mcpTools []mcpToolDef) []ollamaTool {
	out := make([]ollamaTool, 0, len(mcpTools))
	for _, t := range mcpTools {
		var ot ollamaTool
		ot.Type = "function"
		ot.Function.Name = t.Name
		ot.Function.Description = t.Description
		if t.InputSchema != nil {
			ot.Function.Parameters = t.InputSchema
		} else {
			ot.Function.Parameters = map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			}
		}
		out = append(out, ot)
	}
	return out
}

func askOllama(ctx context.Context, hc *http.Client, baseURL, model string, history []ollamaMessage, tools []ollamaTool) (ollamaChatResp, error) {
	reqBody, err := json.Marshal(ollamaChatReq{
		Model:    model,
		Messages: history,
		Tools:    tools,
		Stream:   false,
		Think:    false,
	})
	if err != nil {
		return ollamaChatResp{}, err
	}
	respBytes, err := doJSON(ctx, hc, http.MethodPost, strings.TrimRight(baseURL, "/")+"/api/chat", "", reqBody)
	if err != nil {
		return ollamaChatResp{}, err
	}
	var parsed ollamaChatResp
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return ollamaChatResp{}, err
	}
	if parsed.Error != "" {
		return ollamaChatResp{}, fmt.Errorf("ollama error: %s", parsed.Error)
	}
	return parsed, nil
}

func newRequestID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("agent-%d", time.Now().UnixNano())
	}
	return "agent-" + hex.EncodeToString(b)
}

func doJSON(ctx context.Context, hc *http.Client, method, url, apiKey string, body []byte) ([]byte, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, r)
	if err != nil {
		return nil, err
	}
	reqID := newRequestID()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-Id", reqID)
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("[req_id=%s] %w", reqID, err)
	}
	defer resp.Body.Close()

	out, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("[req_id=%s] %w", reqID, err)
	}
	if resp.StatusCode >= 400 {
		return out, fmt.Errorf("[req_id=%s] HTTP %d (%s): %s", reqID, resp.StatusCode, url, strings.TrimSpace(string(out)))
	}
	return out, nil
}
