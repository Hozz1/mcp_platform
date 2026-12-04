package services

import (
	"context"
	"errors"
	"fmt"
	"sprint1/domain"
	"strings"
)

type mcpServersRepository interface {
	Create(ctx context.Context, srv *domain.MCPServer) (*domain.MCPServer, error)
	ListByUserID(ctx context.Context, userID int64) ([]domain.MCPServer, error)
	DeleteByUserAndName(ctx context.Context, userID int64, name string) error
}

type serversCache interface {
	GetUserServers(userID int64) ([]domain.MCPServer, bool)
	SetUserServers(userID int64, list []domain.MCPServer)
	InvalidateUser(userID int64)
	InvalidateServer(userID int64, serverName string)
}

type MCPServersService struct {
	repo  mcpServersRepository
	cache serversCache
}

func NewMCPServersService(repo mcpServersRepository, cache serversCache) *MCPServersService {
	return &MCPServersService{repo: repo, cache: cache}
}

func (s *MCPServersService) CreateServer(ctx context.Context, srv domain.MCPServer) (*domain.MCPServer, error) {
	rateLimit := srv.RateLimitPerMin
	if rateLimit == 0 {
		rateLimit = 60
	}

	envMap := make(map[string]string, len(srv.EnvJSON))
	for k, v := range srv.EnvJSON {
		envMap[strings.TrimSpace(k)] = v
	}

	created, err := s.repo.Create(ctx, &domain.MCPServer{
		UserID:          srv.UserID,
		Name:            strings.TrimSpace(srv.Name),
		Image:           strings.TrimSpace(srv.Image),
		Endpoint:        strings.TrimSpace(srv.Endpoint),
		EnvJSON:         envMap,
		Status:          domain.ServerStatusPending,
		RateLimitPerMin: rateLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create mcp server: %w", err)
	}

	if s.cache != nil {
		s.cache.InvalidateUser(srv.UserID)
	}

	return created, nil
}

func (s *MCPServersService) ListServers(ctx context.Context, userID int64) ([]domain.MCPServer, error) {
	if s.cache != nil {
		if cached, ok := s.cache.GetUserServers(userID); ok {
			return cached, nil
		}
	}

	list, err := s.repo.ListByUserID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list mcp servers: %w", err)
	}

	if s.cache != nil {
		s.cache.SetUserServers(userID, list)
	}

	return list, nil
}

func (s *MCPServersService) DeleteServer(ctx context.Context, userID int64, name string) error {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return errors.New("server name is required")
	}

	if err := s.repo.DeleteByUserAndName(ctx, userID, cleanName); err != nil {
		return fmt.Errorf("failed to delete mcp server: %w", err)
	}

	if s.cache != nil {
		s.cache.InvalidateServer(userID, cleanName)
	}

	return nil
}
