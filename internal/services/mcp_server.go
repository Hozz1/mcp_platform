package services

import (
	"context"
	"errors"
	"fmt"
	"sprint1/domain"
	"strings"
)

type ContainerRuntime struct {
	ContainerID string
	Endpoint    string
	Status      domain.ServerStatus
}

type containerDispatcher interface {
	StartServer(ctx context.Context, srv domain.MCPServer) (ContainerRuntime, error)
	StopServer(ctx context.Context, srv domain.MCPServer) error
}

type mcpServersRepository interface {
	Create(ctx context.Context, srv *domain.MCPServer) (*domain.MCPServer, error)
	GetByUserAndName(ctx context.Context, userID int64, name string) (*domain.MCPServer, error)
	UpdateRuntime(ctx context.Context, userID int64, name, containerID, endpoint string, status domain.ServerStatus) (*domain.MCPServer, error)
	ListByUserID(ctx context.Context, userID int64) ([]domain.MCPServer, error)
	DeleteByUserAndName(ctx context.Context, userID int64, name string) error
}

type serversCache interface {
	GetUserServers(userID int64) ([]domain.MCPServer, bool)
	SetUserServers(userID int64, list []domain.MCPServer)
	GetRoute(userID int64, serverName, toolName string) (string, bool)
	SetRoute(userID int64, serverName, toolName, endpoint string)
	InvalidateUser(userID int64)
	InvalidateServer(userID int64, serverName string)
}

type MCPServersService struct {
	repo       mcpServersRepository
	dispatcher containerDispatcher
	cache      serversCache
}

func NewMCPServersService(repo mcpServersRepository, dispatcher containerDispatcher, cache serversCache) *MCPServersService {
	return &MCPServersService{
		repo:       repo,
		dispatcher: dispatcher,
		cache:      cache,
	}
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

	cleanName := strings.TrimSpace(srv.Name)
	created, err := s.repo.Create(ctx, &domain.MCPServer{
		UserID:          srv.UserID,
		Name:            cleanName,
		Image:           strings.TrimSpace(srv.Image),
		Endpoint:        strings.TrimSpace(srv.Endpoint),
		EnvJSON:         envMap,
		Status:          domain.ServerStatusPending,
		RateLimitPerMin: rateLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create mcp server: %w", err)
	}

	if s.dispatcher != nil {
		rt, err := s.dispatcher.StartServer(ctx, *created)
		if err != nil {
			_, _ = s.repo.UpdateRuntime(ctx, srv.UserID, cleanName, created.ContainerID, created.Endpoint, domain.ServerStatusError)
			if s.cache != nil {
				s.cache.InvalidateUser(srv.UserID)
			}
			return nil, fmt.Errorf("failed to start mcp container: %w", err)
		}

		status := rt.Status
		if status == "" {
			status = domain.ServerStatusRunning
		}
		endpoint := strings.TrimSpace(rt.Endpoint)
		if endpoint == "" {
			endpoint = created.Endpoint
		}

		updated, err := s.repo.UpdateRuntime(ctx, srv.UserID, cleanName, rt.ContainerID, endpoint, status)
		if err != nil {
			return nil, fmt.Errorf("failed to save container runtime: %w", err)
		}
		created = updated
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

	srv, err := s.repo.GetByUserAndName(ctx, userID, cleanName)
	if err != nil {
		return fmt.Errorf("failed to load mcp server: %w", err)
	}

	if s.dispatcher != nil {
		if err := s.dispatcher.StopServer(ctx, *srv); err != nil {
			return fmt.Errorf("failed to stop mcp container: %w", err)
		}
	}

	if err := s.repo.DeleteByUserAndName(ctx, userID, cleanName); err != nil {
		return fmt.Errorf("failed to delete mcp server: %w", err)
	}

	if s.cache != nil {
		s.cache.InvalidateServer(userID, cleanName)
	}

	return nil
}

func (s *MCPServersService) ResolveToolEndpoint(ctx context.Context, userID int64, serverName, toolName string) (string, *int64, error) {
	cleanServer := strings.TrimSpace(serverName)
	cleanTool := strings.TrimSpace(toolName)

	if s.cache != nil {
		if ep, ok := s.cache.GetRoute(userID, cleanServer, cleanTool); ok && ep != "" {
			return ep, nil, nil
		}
	}

	srv, err := s.repo.GetByUserAndName(ctx, userID, cleanServer)
	if err != nil {
		return "", nil, fmt.Errorf("failed to resolve mcp server: %w", err)
	}

	if srv.Status != domain.ServerStatusRunning || strings.TrimSpace(srv.Endpoint) == "" {
		return "", &srv.ID, fmt.Errorf("failed to resolve mcp server: %w", domain.ErrServerNotFound)
	}

	ep := strings.TrimSpace(srv.Endpoint)
	if s.cache != nil && cleanTool != "" {
		s.cache.SetRoute(userID, cleanServer, cleanTool, ep)
	}

	return ep, &srv.ID, nil
}
