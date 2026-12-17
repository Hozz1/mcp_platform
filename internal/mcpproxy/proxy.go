package mcpproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sprint1/domain"
	"sprint1/internal/authlimit"
	"sprint1/internal/cache"
	"strings"
	"time"
)

type keyAuthenticator interface {
	AuthenticateBearer(ctx context.Context, authHeader string) (*domain.APIKey, error)
}

type serversProvider interface {
	ListServers(ctx context.Context, userID int64) ([]domain.MCPServer, error)
}

type toolsCache interface {
	GetUserTools(userID int64) ([]cache.ToolRoute, bool)
	SetUserTools(userId int64, list []cache.ToolRoute)
	SetRoute(userID int64, serverName, toolName, endpoint string)
}

type callLogsWriter interface {
	Create(ctx context.Context, l *domain.CallLog) error
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type callToolParams struct {
	Name string `json:"name"`
}

type mcpToolItem struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
}

type toolsListResponse struct {
	Result struct {
		Tools []mcpToolItem `json:"tools"`
	} `json:"result"`
}

type Proxy struct {
	auth       keyAuthenticator
	servers    serversProvider
	cache      toolsCache
	limiter    authlimit.RateLimiter
	callLogs   callLogsWriter
	httpClient *http.Client
}

func New(
	auth keyAuthenticator,
	servers serversProvider,
	cache toolsCache,
	limiter authlimit.RateLimiter,
	callLogs callLogsWriter,
	timeout time.Duration,
) *Proxy {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Proxy{
		auth:       auth,
		servers:    servers,
		cache:      cache,
		limiter:    limiter,
		callLogs:   callLogs,
		httpClient: &http.Client{Timeout: timeout},
	}
}

func (p *Proxy) recordLog(r *http.Request, entry domain.CallLog, start time.Time) {
	if p.callLogs == nil {
		return
	}
	entry.DurationMs = time.Since(start).Milliseconds()

	logCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()

	if err := p.callLogs.Create(logCtx, &entry); err != nil {
		slog.Warn("failed to record call log", "err", err, "method", entry.Method, "status", entry.Status)
	}
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()

	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var logEntry domain.CallLog
	logEntry.Status = "error"

	apiKey, err := p.auth.AuthenticateBearer(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		logEntry.ErrorMessage = "invalid or missing api key"
		p.recordLog(r, logEntry, start)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "invalid or missing api key",
		})
		return
	}

	uid := apiKey.UserID
	kid := apiKey.ID
	logEntry.UserID = &uid
	logEntry.APIKeyID = &kid

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		logEntry.ErrorMessage = "failed to read request body"
		p.recordLog(r, logEntry, start)

		authlimit.WriteJSONRPCError(w, nil, -32700, "failed to read request body", nil)
		return
	}

	var req rpcRequest
	if err := json.Unmarshal(rawBody, &req); err != nil {
		logEntry.ErrorMessage = "parse error"
		p.recordLog(r, logEntry, start)

		authlimit.WriteJSONRPCError(w, nil, -32700, "parse error", nil)
		return
	}

	logEntry.Method = strings.TrimSpace(req.Method)

	if logEntry.Method == "" || (req.JSONRPC != "" && req.JSONRPC != "2.0") {
		logEntry.ErrorMessage = "invalid request"
		p.recordLog(r, logEntry, start)

		authlimit.WriteJSONRPCError(w, req.ID, -32600, "invalid request", nil)
		return
	}

	if p.limiter != nil {
		limit := apiKey.RateLimitPerMin
		if limit <= 0 {
			limit = 60
		}
		decision, err := p.limiter.Allow(r.Context(), fmt.Sprintf("key:%d", apiKey.ID), limit)
		if err != nil {
			logEntry.ErrorMessage = "rate limiter error"
			p.recordLog(r, logEntry, start)

			authlimit.WriteJSONRPCError(w, req.ID, -32603, "rate limiter error", nil)
			return
		}
		if !decision.Allowed {
			logEntry.Status = "rate_limited"
			logEntry.ErrorMessage = "rate limit exceeded"
			p.recordLog(r, logEntry, start)

			authlimit.WriteRateLimitError(w, req.ID, decision)
			return
		}
	}

	list, err := p.servers.ListServers(r.Context(), apiKey.UserID)
	if err != nil {
		logEntry.ErrorMessage = "failed to load mcp servers"
		p.recordLog(r, logEntry, start)

		authlimit.WriteJSONRPCError(w, req.ID, -32603, "failed to load mcp servers", nil)
		return
	}

	if req.Method == "tools/list" {
		allTools, routes, okAny := p.aggregateAllTools(r.Context(), list)
		if !okAny {
			logEntry.ErrorMessage = "no active mcp server endpoint configured"
			p.recordLog(r, logEntry, start)

			authlimit.WriteJSONRPCError(w, req.ID, -32601, "no active mcp server endpoint configured", nil)
			return
		}
		if p.cache != nil {
			p.cache.SetUserTools(apiKey.UserID, routes)
			for _, rt := range routes {
				p.cache.SetRoute(apiKey.UserID, rt.ServerName, rt.ToolName, rt.Endpoint)
			}
		}

		logEntry.Status = "ok"
		p.recordLog(r, logEntry, start)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"tools": allTools,
			},
		})
		return
	}

	targetSrv, okTarget := pickDefaultServer(list)
	target := targetSrv.Endpoint

	if req.Method == "tools/call" {
		var tp callToolParams
		if len(req.Params) == 0 || json.Unmarshal(req.Params, &tp) != nil || strings.TrimSpace(tp.Name) == "" {
			logEntry.ErrorMessage = "invalid params: tool name is required"
			p.recordLog(r, logEntry, start)

			authlimit.WriteJSONRPCError(w, req.ID, -32602, "invalid params: tool name is required", nil)
			return
		}

		toolName := strings.TrimSpace(tp.Name)
		logEntry.ToolName = toolName

		route, err := p.resolveToolRoute(r.Context(), apiKey.UserID, list, toolName)
		if err != nil {
			logEntry.ErrorMessage = "unknown tool"
			p.recordLog(r, logEntry, start)

			authlimit.WriteJSONRPCError(w, req.ID, -32601, "unknown tool", nil)
			return
		}

		logEntry.ServerName = route.ServerName
		if srvID, ok := findServerID(list, route.ServerName); ok {
			logEntry.ServerID = &srvID
		}
		target = route.Endpoint
	} else if okTarget {
		sid := targetSrv.ID
		logEntry.ServerID = &sid
		logEntry.ServerName = targetSrv.Name
	}

	if strings.TrimSpace(target) == "" {
		logEntry.ErrorMessage = "no active mcp server endpoint configured"
		p.recordLog(r, logEntry, start)

		authlimit.WriteJSONRPCError(w, req.ID, -32601, "no active mcp server endpoint configured", nil)
		return
	}

	upstreamResp, err := p.forward(r.Context(), target, rawBody)
	if err != nil {
		if isTimeoutError(err) {
			logEntry.ErrorMessage = "upstream mcp server timeout"
			p.recordLog(r, logEntry, start)

			authlimit.WriteJSONRPCError(w, req.ID, -32603, "upstream mcp server timeout", nil)
			return
		}
		logEntry.ErrorMessage = "failed to reach upstream mcp server"
		p.recordLog(r, logEntry, start)

		authlimit.WriteJSONRPCError(w, req.ID, -32603, "failed to reach upstream mcp server", nil)
		return
	}

	logEntry.Status = "ok"
	p.recordLog(r, logEntry, start)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(upstreamResp)
}

func (p *Proxy) aggregateAllTools(ctx context.Context, servers []domain.MCPServer) ([]mcpToolItem, []cache.ToolRoute, bool) {
	var allTools []mcpToolItem
	var routes []cache.ToolRoute
	seen := map[string]bool{}
	anyActive := false

	for _, srv := range servers {
		ep := strings.TrimSpace(srv.Endpoint)
		if ep == "" {
			continue
		}
		anyActive = true

		items, err := p.fetchServerToolDefs(ctx, ep)
		if err != nil {
			continue
		}

		for _, item := range items {
			name := strings.TrimSpace(item.Name)
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			item.Name = name
			allTools = append(allTools, item)
			routes = append(routes, cache.ToolRoute{
				ServerName: srv.Name,
				ToolName:   name,
				Endpoint:   ep,
			})
		}
	}

	return allTools, routes, anyActive
}

func (p *Proxy) resolveToolRoute(
	ctx context.Context,
	userID int64,
	servers []domain.MCPServer,
	toolName string,
) (cache.ToolRoute, error) {
	if p.cache != nil {
		if routes, ok := p.cache.GetUserTools(userID); ok {
			for _, rt := range routes {
				if rt.ToolName == toolName {
					return rt, nil
				}
			}
		}
	}

	_, discovered, _ := p.aggregateAllTools(ctx, servers)
	if p.cache != nil && len(discovered) > 0 {
		p.cache.SetUserTools(userID, discovered)
		for _, rt := range discovered {
			p.cache.SetRoute(userID, rt.ServerName, rt.ToolName, rt.Endpoint)
		}
	}

	for _, rt := range discovered {
		if rt.ToolName == toolName {
			return rt, nil
		}
	}

	return cache.ToolRoute{}, fmt.Errorf("tool %q not found", toolName)
}

func (p *Proxy) fetchServerToolDefs(ctx context.Context, endpoint string) ([]mcpToolItem, error) {
	payload, err := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "tools/list",
	})
	if err != nil {
		return nil, err
	}

	fetchCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	rawResp, err := p.forward(fetchCtx, endpoint, payload)
	if err != nil {
		return nil, err
	}

	var parsed toolsListResponse
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return nil, err
	}

	return parsed.Result.Tools, nil
}

func findServerID(servers []domain.MCPServer, name string) (int64, bool) {
	for _, s := range servers {
		if s.Name == name {
			return s.ID, true
		}
	}
	return 0, false
}

func isTimeoutError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func pickDefaultServer(servers []domain.MCPServer) (domain.MCPServer, bool) {
	for _, s := range servers {
		if strings.TrimSpace(s.Endpoint) != "" {
			return s, true
		}
	}
	return domain.MCPServer{}, false
}

func (p *Proxy) forward(ctx context.Context, endpoint string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("upstream returned status %d", resp.StatusCode)
	}
	return respBody, nil
}
