package cache

import (
	"fmt"
	"sprint1/domain"
	"strings"
	"sync"
	"time"
)

type ToolRoute struct {
	ServerName string
	ToolName   string
	Endpoint   string
}

type cacheItem[T any] struct {
	val       T
	expiresAt time.Time
}

type store[K comparable, V any] struct {
	mu    sync.RWMutex
	ttl   time.Duration
	items map[K]cacheItem[V]
}

func newStore[K comparable, V any](ttl time.Duration) *store[K, V] {
	return &store[K, V]{
		ttl:   ttl,
		items: make(map[K]cacheItem[V]),
	}
}

func (s *store[K, V]) get(key K, now time.Time) (V, bool) {
	var zero V
	s.mu.RLock()
	it, ok := s.items[key]
	s.mu.RUnlock()
	if !ok {
		return zero, false
	}
	if !now.Before(it.expiresAt) {
		s.mu.Lock()
		if cur, exists := s.items[key]; exists && !now.Before(cur.expiresAt) {
			delete(s.items, key)
		}
		s.mu.Unlock()
		return zero, false
	}
	return it.val, true
}

func (s *store[K, V]) set(key K, val V, now time.Time) {
	s.mu.Lock()
	s.items[key] = cacheItem[V]{val: val, expiresAt: now.Add(s.ttl)}
	s.mu.Unlock()
}

func (s *store[K, V]) del(key K) {
	s.mu.Lock()
	delete(s.items, key)
	s.mu.Unlock()
}

type Cache struct {
	now         func() time.Time
	apiKeys     *store[string, domain.APIKey]
	userServers *store[int64, []domain.MCPServer]
	userTools   *store[int64, []ToolRoute]
	routes      *store[string, string]
}

func NewCache(keyTTL, serversTTL, routeTTL time.Duration) *Cache {
	return &Cache{
		now:         time.Now,
		apiKeys:     newStore[string, domain.APIKey](keyTTL),
		userServers: newStore[int64, []domain.MCPServer](serversTTL),
		userTools:   newStore[int64, []ToolRoute](serversTTL),
		routes:      newStore[string, string](routeTTL),
	}
}

func (c *Cache) GetAPIKey(hash string) (domain.APIKey, bool) {
	return c.apiKeys.get(hash, c.now())
}

func (c *Cache) SetAPIKey(hash string, k domain.APIKey) {
	c.apiKeys.set(hash, k, c.now())
}

func (c *Cache) DeleteAPIKey(hash string) {
	c.apiKeys.del(hash)
}

func (c *Cache) GetUserServers(userID int64) ([]domain.MCPServer, bool) {
	list, ok := c.userServers.get(userID, c.now())
	if !ok {
		return nil, false
	}
	cp := make([]domain.MCPServer, len(list))
	copy(cp, list)
	return cp, true
}

func (c *Cache) SetUserServers(userID int64, list []domain.MCPServer) {
	cp := make([]domain.MCPServer, len(list))
	copy(cp, list)
	c.userServers.set(userID, cp, c.now())
}

func (c *Cache) GetUserTools(userID int64) ([]ToolRoute, bool) {
	list, ok := c.userTools.get(userID, c.now())
	if !ok {
		return nil, false
	}
	cp := make([]ToolRoute, len(list))
	copy(cp, list)
	return cp, true
}

func (c *Cache) SetUserTools(userID int64, list []ToolRoute) {
	cp := make([]ToolRoute, len(list))
	copy(cp, list)
	c.userTools.set(userID, cp, c.now())
}

func (c *Cache) GetRoute(userID int64, serverName, toolName string) (string, bool) {
	k := fmt.Sprintf("%d:%s__%s", userID, serverName, toolName)
	return c.routes.get(k, c.now())
}

func (c *Cache) SetRoute(userID int64, serverName, toolName, endpoint string) {
	k := fmt.Sprintf("%d:%s__%s", userID, serverName, toolName)
	c.routes.set(k, endpoint, c.now())
}

func (c *Cache) InvalidateUser(userID int64) {
	c.userServers.del(userID)
	c.userTools.del(userID)

	prefix := fmt.Sprintf("%d:", userID)
	c.routes.mu.Lock()
	for k := range c.routes.items {
		if strings.HasPrefix(k, prefix) {
			delete(c.routes.items, k)
		}
	}
	c.routes.mu.Unlock()
}

func (c *Cache) InvalidateServer(userID int64, serverName string) {
	c.userServers.del(userID)
	c.userTools.del(userID)

	prefix := fmt.Sprintf("%d:%s__", userID, serverName)
	c.routes.mu.Lock()
	for k := range c.routes.items {
		if strings.HasPrefix(k, prefix) {
			delete(c.routes.items, k)
		}
	}
	c.routes.mu.Unlock()
}
