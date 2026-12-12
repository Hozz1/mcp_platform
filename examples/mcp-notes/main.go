package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type callToolParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

type noteStore struct {
	mu    sync.RWMutex
	tag   string
	notes map[string]string
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8082"
	}
	mcpPath := os.Getenv("MCP_PATH")
	if mcpPath == "" {
		mcpPath = "/mcp"
	}
	notesTag := os.Getenv("NOTES_TAG")
	if notesTag == "" {
		notesTag = "default"
	}

	store := &noteStore{
		tag:   notesTag,
		notes: make(map[string]string),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"status":"ok","service":"mcp-notes","notes_tag":%q}`, store.tag)
	})

	mux.HandleFunc(mcpPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		var req rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeRPC(w, rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "parse error"},
			})
			return
		}

		switch req.Method {
		case "initialize":
			writeRPC(w, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"protocolVersion": "2024-11-05",
					"serverInfo": map[string]any{
						"name":    "mcp-notes",
						"version": "0.1.0",
					},
					"capabilities": map[string]any{
						"tools": map[string]any{},
					},
				},
			})

		case "tools/list":
			writeRPC(w, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"tools": []map[string]any{
						{
							"name":        "put_note",
							"description": "Saves a note under a key with NOTES_TAG context",
							"inputSchema": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"key":  map[string]any{"type": "string"},
									"text": map[string]any{"type": "string"},
								},
								"required": []string{"key", "text"},
							},
						},
						{
							"name":        "get_note",
							"description": "Reads a saved note by key",
							"inputSchema": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"key": map[string]any{"type": "string"},
								},
								"required": []string{"key"},
							},
						},
					},
				},
			})

		case "tools/call":
			var p callToolParams
			if err := json.Unmarshal(req.Params, &p); err != nil {
				writeRPC(w, rpcResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   &rpcError{Code: -32602, Message: "invalid params"},
				})
				return
			}

			switch p.Name {
			case "put_note":
				key, okK := p.Arguments["key"].(string)
				text, okT := p.Arguments["text"].(string)
				if !okK || key == "" || !okT {
					writeRPC(w, rpcResponse{
						JSONRPC: "2.0",
						ID:      req.ID,
						Error:   &rpcError{Code: -32602, Message: "key and text are required"},
					})
					return
				}

				store.mu.Lock()
				store.notes[key] = text
				tag := store.tag
				store.mu.Unlock()

				msg := fmt.Sprintf("[%s] saved key=%q", tag, key)
				writeRPC(w, rpcResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: map[string]any{
						"content": []map[string]any{{"type": "text", "text": msg}},
					},
				})

			case "get_note":
				key, okK := p.Arguments["key"].(string)
				if !okK || key == "" {
					writeRPC(w, rpcResponse{
						JSONRPC: "2.0",
						ID:      req.ID,
						Error:   &rpcError{Code: -32602, Message: "key is required"},
					})
					return
				}

				store.mu.RLock()
				text, exists := store.notes[key]
				tag := store.tag
				store.mu.RUnlock()

				if !exists {
					writeRPC(w, rpcResponse{
						JSONRPC: "2.0",
						ID:      req.ID,
						Error:   &rpcError{Code: -32602, Message: "note not found"},
					})
					return
				}

				msg := fmt.Sprintf("[%s] %s: %s", tag, key, text)
				writeRPC(w, rpcResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: map[string]any{
						"content": []map[string]any{{"type": "text", "text": msg}},
					},
				})

			default:
				writeRPC(w, rpcResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   &rpcError{Code: -32601, Message: "unknown tool"},
				})
			}

		default:
			writeRPC(w, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32601, Message: "method not found"},
			})
		}
	})

	addr := ":" + port
	log.Printf("mcp-notes listening on %s%s (NOTES_TAG=%s)", addr, mcpPath, notesTag)
	log.Fatal(http.ListenAndServe(addr, mux))
}

func writeRPC(w http.ResponseWriter, resp rpcResponse) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}
