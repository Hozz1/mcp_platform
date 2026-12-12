package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"sprint1/internal/dockerdisp"
)

type rpcReq struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

func main() {
	platformURL := flag.String("platform-url", "", "Optional go-platform base URL, e.g. http://localhost:8080")
	apiKey := flag.String("api-key", "", "API key for go-platform")
	image := flag.String("image", "mcp-notes:latest", "MCP image for dockerdisp check")
	containerName := flag.String("container-name", "mcp-notes-e2e", "Ephemeral container name")
	networkName := flag.String("network", "mcp_net", "Docker network name")
	port := flag.Int("port", 8082, "Container internal port")
	notesTag := flag.String("notes-tag", "e2e-demo", "NOTES_TAG env var")
	stopID := flag.String("stop-id", "", "Stop and remove existing container ID twice (idempotency check)")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if *stopID != "" {
		disp, err := dockerdisp.New(*networkName)
		if err != nil {
			log.Fatalf("init dockerdisp: %v", err)
		}
		defer disp.Close()

		if err := disp.StopAndRemove(ctx, *stopID); err != nil {
			log.Fatalf("first StopAndRemove: %v", err)
		}
		fmt.Println("[1] First StopAndRemove ok")

		if err := disp.StopAndRemove(ctx, *stopID); err != nil {
			log.Fatalf("second StopAndRemove: %v", err)
		}
		fmt.Println("[2] Second StopAndRemove ok (idempotent)")
		return
	}

	httpClient := &http.Client{Timeout: 5 * time.Second}

	if *platformURL == "" {
		runStandaloneDemo(ctx, httpClient, *networkName, *containerName, *image, *port, *notesTag)
		return
	}

	runPlatformDemo(ctx, httpClient, *platformURL, *apiKey, *networkName, *containerName, *image, *port, *notesTag)
}

func runStandaloneDemo(ctx context.Context, hc *http.Client, netName, cname, img string, port int, tag string) {
	disp, err := dockerdisp.New(netName)
	if err != nil {
		log.Fatalf("init dockerdisp: %v", err)
	}
	defer disp.Close()

	res, err := disp.RunContainer(ctx, dockerdisp.RunRequest{
		ContainerName: cname,
		Image:         img,
		Port:          port,
		Env: map[string]string{
			"PORT":      fmt.Sprintf("%d", port),
			"NOTES_TAG": tag,
		},
	})
	if err != nil {
		log.Fatalf("run container: %v", err)
	}
	defer func() {
		if err := disp.StopAndRemove(ctx, res.ContainerID); err != nil {
			log.Printf("cleanup warning: %v", err)
		}
	}()

	fmt.Printf("[1] Container started: id=%s ip=%s internal_url=%s\n", res.ContainerID[:12], res.ContainerIP, res.TargetURL)

	// Проверка, что внутри сети контейнер отвечает по внутреннему адресу (если запущено из контейнера в mcp_net)
	// или локально, если порт проброшен
	baseURL := fmt.Sprintf("http://localhost:%d/mcp", port)
	time.Sleep(1 * time.Second)

	callRPC(hc, baseURL, rpcReq{JSONRPC: "2.0", ID: 1, Method: "initialize"}, "[2] initialize")
	callRPC(hc, baseURL, rpcReq{JSONRPC: "2.0", ID: 2, Method: "tools/list"}, "[3] tools/list")
	callRPC(hc, baseURL, rpcReq{
		JSONRPC: "2.0",
		ID:      3,
		Method:  "tools/call",
		Params: map[string]any{
			"name":      "put_note",
			"arguments": map[string]any{"key": "demo", "text": "hello from e2e agent"},
		},
	}, "[4] tools/call put_note")
	callRPC(hc, baseURL, rpcReq{
		JSONRPC: "2.0",
		ID:      4,
		Method:  "tools/call",
		Params: map[string]any{
			"name":      "get_note",
			"arguments": map[string]any{"key": "demo"},
		},
	}, "[5] tools/call get_note")

	// Негативный сценарий: вызов несуществующего инструмента
	callRPC(hc, baseURL, rpcReq{
		JSONRPC: "2.0",
		ID:      5,
		Method:  "tools/call",
		Params: map[string]any{
			"name":      "non_existent_tool",
			"arguments": map[string]any{},
		},
	}, "[6] negative check (unknown tool)")

	if err := disp.StopAndRemove(ctx, res.ContainerID); err != nil {
		log.Fatalf("stop and remove: %v", err)
	}
	fmt.Println("[7] Container stopped and removed.")
}

func runPlatformDemo(ctx context.Context, hc *http.Client, baseURL, apiKey, netName, cname, img string, port int, tag string) {
	_ = ctx
	_ = netName

	if apiKey == "" {
		body, _ := json.Marshal(map[string]any{
			"name":      "demo-agent",
			"key_label": "e2e",
		})
		resp, err := doJSON(hc, http.MethodPost, baseURL+"/register", "", body)
		if err != nil {
			log.Fatalf("register user: %v", err)
		}
		var parsed map[string]any
		_ = json.Unmarshal(resp, &parsed)
		if k, ok := parsed["token"].(string); ok {
			apiKey = k
		} else if k, ok := parsed["api_key"].(string); ok {
			apiKey = k
		} else if k, ok := parsed["key"].(string); ok {
			apiKey = k
		}
		fmt.Printf("[1] Register response: %s\n", string(resp))
	}

	regPayload, _ := json.Marshal(map[string]any{
		"name":  cname,
		"image": img,
		"port":  port,
		"env": map[string]string{
			"PORT":      fmt.Sprintf("%d", port),
			"NOTES_TAG": tag,
		},
	})
	regResp, err := doJSON(hc, http.MethodPost, baseURL+"/servers", apiKey, regPayload)
	if err != nil {
		log.Fatalf("register server: %v", err)
	}
	fmt.Printf("[2] Created server: %s\n", string(regResp))

	mcpEndpoint := baseURL + "/mcp"
	callRPCWithKey(hc, mcpEndpoint, apiKey, rpcReq{JSONRPC: "2.0", ID: 1, Method: "initialize"}, "[3] initialize")
	callRPCWithKey(hc, mcpEndpoint, apiKey, rpcReq{JSONRPC: "2.0", ID: 2, Method: "tools/list"}, "[4] tools/list")
	callRPCWithKey(hc, mcpEndpoint, apiKey, rpcReq{
		JSONRPC: "2.0",
		ID:      3,
		Method:  "tools/call",
		Params: map[string]any{
			"name":      "add_numbers",
			"arguments": map[string]any{"a": 7, "b": 8},
		},
	}, "[5] tools/call add_numbers")
	callRPCWithKey(hc, mcpEndpoint, apiKey, rpcReq{
		JSONRPC: "2.0",
		ID:      4,
		Method:  "tools/call",
		Params: map[string]any{
			"name":      "put_note",
			"arguments": map[string]any{"key": "k1", "text": "v1"},
		},
	}, "[6] tools/call put_note")
	callRPCWithKey(hc, mcpEndpoint, apiKey, rpcReq{
		JSONRPC: "2.0",
		ID:      5,
		Method:  "tools/call",
		Params: map[string]any{
			"name":      "get_note",
			"arguments": map[string]any{"key": "k1"},
		},
	}, "[7] tools/call get_note")
	callRPCWithKey(hc, mcpEndpoint, apiKey, rpcReq{
		JSONRPC: "2.0",
		ID:      6,
		Method:  "tools/call",
		Params: map[string]any{
			"name":      "unknown_tool",
			"arguments": map[string]any{},
		},
	}, "[8] negative check (unknown tool)")

	delResp, err := doJSON(hc, http.MethodDelete, baseURL+"/servers/"+cname, apiKey, nil)
	if err != nil {
		log.Fatalf("delete server: %v", err)
	}
	fmt.Printf("[9] DELETE /servers/%s: %s\n", cname, string(delResp))
}

func callRPC(hc *http.Client, url string, payload rpcReq, label string) {
	callRPCWithKey(hc, url, "", payload, label)
}

func callRPCWithKey(hc *http.Client, url, apiKey string, payload rpcReq, label string) {
	raw, err := json.Marshal(payload)
	if err != nil {
		log.Fatalf("%s marshal: %v", label, err)
	}
	resp, err := doJSON(hc, http.MethodPost, url, apiKey, raw)
	if err != nil {
		log.Fatalf("%s request failed: %v", label, err)
	}
	fmt.Printf("%s -> %s\n", label, string(resp))
}

func doJSON(hc *http.Client, method, url, apiKey string, body []byte) ([]byte, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	out, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return out, fmt.Errorf("status %d: %s", resp.StatusCode, string(out))
	}
	return out, nil
}
