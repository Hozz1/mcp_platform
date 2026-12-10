package services

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sprint1/domain"
	"strings"
	"sync"
	"time"
)

var ErrRateLimited = errors.New("rate limit exceeded")

type rateLimiter interface {
	Allow(key string, limitPerMin int, now time.Time) bool
}

type fixedWindowLimiter struct {
	mu      sync.Mutex
	buckets map[string]windowBucket
}

type windowBucket struct {
	window int64
	count  int
}

func NewFixedWindowLimiter() *fixedWindowLimiter {
	return &fixedWindowLimiter{buckets: make(map[string]windowBucket)}
}

func (l *fixedWindowLimiter) Allow(key string, limitPerMin int, now time.Time) bool {
	if limitPerMin <= 0 {
		return true
	}
	win := now.Unix() / 60

	l.mu.Lock()
	defer l.mu.Unlock()

	b := l.buckets[key]
	if b.window != win {
		l.buckets[key] = windowBucket{window: win, count: 1}
		return true
	}
	if b.count >= limitPerMin {
		return false
	}
	b.count++
	l.buckets[key] = b
	return true
}

type GatewayCallService struct {
	servers    *MCPServersService
	logs       *CallLogsService
	limiter    rateLimiter
	httpClient *http.Client
}

func NewGatewayCallService(servers *MCPServersService, logs *CallLogsService, limiter rateLimiter, httpClient *http.Client) *GatewayCallService {
	if limiter == nil {
		limiter = NewFixedWindowLimiter()
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}
	return &GatewayCallService{
		servers:    servers,
		logs:       logs,
		limiter:    limiter,
		httpClient: httpClient,
	}
}

type InvokeToolInput struct {
	UserID    int64
	APIKeyID  int64
	RateLimit int
	Method    string
	ToolName  string
	Payload   any
}

func (s *GatewayCallService) Invoke(ctx context.Context, in InvokeToolInput) ([]byte, error) {
	start := time.Now()
	uid := in.UserID
	kid := in.APIKeyID

	serverName, cleanTool, ok := strings.Cut(strings.TrimSpace(in.ToolName), "__")
	if !ok || strings.TrimSpace(serverName) == "" || strings.TrimSpace(cleanTool) == "" {
		s.logs.Record(ctx, domain.CallLog{
			UserID:       &uid,
			APIKeyID:     &kid,
			ServerName:   serverName,
			ToolName:     in.ToolName,
			Method:       in.Method,
			Status:       "upstream_error",
			ErrorMessage: "invalid tool name format",
			DurationMs:   time.Since(start).Milliseconds(),
		})
		return nil, domain.ErrServerNotFound
	}

	if !s.limiter.Allow(fmt.Sprintf("key:%d", in.APIKeyID), in.RateLimit, time.Now()) {
		s.logs.Record(ctx, domain.CallLog{
			UserID:       &uid,
			APIKeyID:     &kid,
			ServerName:   serverName,
			ToolName:     cleanTool,
			Method:       in.Method,
			Status:       "rate_limited",
			ErrorMessage: "rate limit exceeded",
			DurationMs:   time.Since(start).Milliseconds(),
		})
		return nil, ErrRateLimited
	}

	endpoint, serverID, err := s.servers.ResolveToolEndpoint(ctx, in.UserID, serverName, cleanTool)
	if err != nil {
		s.logs.Record(ctx, domain.CallLog{
			UserID:       &uid,
			APIKeyID:     &kid,
			ServerID:     serverID,
			ServerName:   serverName,
			ToolName:     cleanTool,
			Method:       in.Method,
			Status:       "upstream_error",
			ErrorMessage: "target mcp server unavailable",
			DurationMs:   time.Since(start).Milliseconds(),
		})
		return nil, fmt.Errorf("failed to resolve endpoint: %w", err)
	}

	bodyBytes, err := json.Marshal(map[string]any{
		"method": in.Method,
		"tool":   cleanTool,
		"params": in.Payload,
	})
	if err != nil {
		s.logs.Record(ctx, domain.CallLog{
			UserID:       &uid,
			APIKeyID:     &kid,
			ServerID:     serverID,
			ServerName:   serverName,
			ToolName:     cleanTool,
			Method:       in.Method,
			Status:       "upstream_error",
			ErrorMessage: "failed to encode request payload",
			DurationMs:   time.Since(start).Milliseconds(),
		})
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint, "/")+"/call", bytes.NewReader(bodyBytes))
	if err != nil {
		s.logs.Record(ctx, domain.CallLog{
			UserID:       &uid,
			APIKeyID:     &kid,
			ServerID:     serverID,
			ServerName:   serverName,
			ToolName:     cleanTool,
			Method:       in.Method,
			Status:       "upstream_error",
			ErrorMessage: "failed to build upstream request",
			DurationMs:   time.Since(start).Milliseconds(),
		})
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		s.logs.Record(ctx, domain.CallLog{
			UserID:       &uid,
			APIKeyID:     &kid,
			ServerID:     serverID,
			ServerName:   serverName,
			ToolName:     cleanTool,
			Method:       in.Method,
			Status:       "upstream_error",
			ErrorMessage: "upstream request failed",
			DurationMs:   time.Since(start).Milliseconds(),
		})
		return nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode >= http.StatusBadRequest {
		s.logs.Record(ctx, domain.CallLog{
			UserID:       &uid,
			APIKeyID:     &kid,
			ServerID:     serverID,
			ServerName:   serverName,
			ToolName:     cleanTool,
			Method:       in.Method,
			Status:       "upstream_error",
			ErrorMessage: "upstream returned error status",
			DurationMs:   time.Since(start).Milliseconds(),
		})
		return nil, fmt.Errorf("upstream status %d", resp.StatusCode)
	}

	s.logs.Record(ctx, domain.CallLog{
		UserID:     &uid,
		APIKeyID:   &kid,
		ServerID:   serverID,
		ServerName: serverName,
		ToolName:   cleanTool,
		Method:     in.Method,
		Status:     "ok",
		DurationMs: time.Since(start).Milliseconds(),
	})

	return respBody, nil
}
