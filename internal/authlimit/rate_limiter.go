package authlimit

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type Decision struct {
	Allowed    bool
	Limit      int
	Remaining  int
	RetryAfter time.Duration
}

type RateLimiter interface {
	Allow(ctx context.Context, keyID string, limit int) (Decision, error)
}

type windowEntry struct {
	start time.Time
	count int
}

type MemoryLimiter struct {
	mu      sync.Mutex
	window  time.Duration
	entries map[string]*windowEntry
}

func NewMemoryLimiter(window time.Duration) *MemoryLimiter {
	if window <= 0 {
		window = time.Minute
	}
	return &MemoryLimiter{
		window:  window,
		entries: make(map[string]*windowEntry),
	}
}

func (l *MemoryLimiter) Allow(ctx context.Context, keyID string, limit int) (Decision, error) {
	if err := ctx.Err(); err != nil {
		return Decision{}, err
	}
	if limit <= 0 {
		return Decision{Allowed: false, Limit: 0, Remaining: 0, RetryAfter: l.window}, nil
	}

	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	e, ok := l.entries[keyID]
	if !ok || now.Sub(e.start) >= l.window {
		l.entries[keyID] = &windowEntry{start: now, count: 1}
		return Decision{Allowed: true, Limit: limit, Remaining: limit - 1}, nil
	}

	if e.count >= limit {
		rem := l.window - now.Sub(e.start)
		if rem < 0 {
			rem = 0
		}
		return Decision{Allowed: false, Limit: limit, Remaining: 0, RetryAfter: rem}, nil
	}

	e.count++
	return Decision{Allowed: true, Limit: limit, Remaining: limit - e.count}, nil
}

func WriteJSONRPCError(w http.ResponseWriter, id any, code int, message string, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)

	errObj := map[string]any{
		"code":    code,
		"message": message,
	}
	if data != nil {
		errObj["data"] = data
	}

	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   errObj,
	})
}

func WriteRateLimitError(w http.ResponseWriter, id any, d Decision) {
	retrySec := max(1, int(d.RetryAfter.Seconds()+0.999))
	w.Header().Set("Retry-After", strconv.Itoa(retrySec))
	WriteJSONRPCError(w, id, -32029, "Rate limit exceeded", map[string]any{
		"limit":       d.Limit,
		"retry_after": retrySec,
	})
}