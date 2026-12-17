package services

import (
	"context"
	"errors"
	"fmt"
	"sprint1/domain"
	"sprint1/internal/dockerdisp"
	"strconv"
	"strings"
	"time"
)

type mcpServersRepository interface {
	Create(ctx context.Context, srv *domain.MCPServer) (*domain.MCPServer, error)
	GetByUserAndName(ctx context.Context, userID int64, name string) (*domain.MCPServer, error)
	UpdateContainer(ctx context.Context, id int64, containerID string, endpoint string, status domain.ServerStatus) error
	ListByUserID(ctx context.Context, userID int64) ([]domain.MCPServer, error)
	DeleteByUserAndName(ctx context.Context, userID int64, name string) error
}

type serversCache interface {
	GetUserServers(userID int64) ([]domain.MCPServer, bool)
	SetUserServers(userID int64, list []domain.MCPServer)
	InvalidateUser(userID int64)
	InvalidateServer(userID int64, serverName string)
}

type containerDispatcher interface {
	RunContainer(ctx context.Context, req dockerdisp.RunRequest) (dockerdisp.RunResult, error)
	StopAndRemove(ctx context.Context, containerID string) error
}

type MCPServersService struct {
	repo       mcpServersRepository
	cache      serversCache
	dispatcher containerDispatcher
}

func NewMCPServersService(repo mcpServersRepository, cache serversCache, dispatcher containerDispatcher) *MCPServersService {
	return &MCPServersService{
		repo:       repo,
		cache:      cache,
		dispatcher: dispatcher,
	}
}

func (s *MCPServersService) CreateServer(ctx context.Context, srv domain.MCPServer) (*domain.MCPServer, error) {
	rateLimit := srv.RateLimitPerMin
	if rateLimit == 0 {
		rateLimit = 60
	}

	cleanName := strings.TrimSpace(srv.Name)
	cleanImage := strings.TrimSpace(srv.Image)
	cleanEndpoint := strings.TrimSpace(srv.Endpoint)

	envMap := make(map[string]string, len(srv.EnvJSON))
	for k, v := range srv.EnvJSON {
		envMap[strings.TrimSpace(k)] = v
	}

	created, err := s.repo.Create(ctx, &domain.MCPServer{
		UserID:          srv.UserID,
		Name:            cleanName,
		Image:           cleanImage,
		Endpoint:        cleanEndpoint,
		EnvJSON:         envMap,
		Status:          domain.ServerStatusPending,
		RateLimitPerMin: rateLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create mcp server: %w", err)
	}

	if cleanImage != "" && s.dispatcher != nil {
		port := parsePort(envMap["PORT"], 8080)
		containerName := fmt.Sprintf("mcp-u%d-%s", srv.UserID, cleanName)

		runRes, runErr := s.dispatcher.RunContainer(ctx, dockerdisp.RunRequest{
			ContainerName: containerName,
			Image:         cleanImage,
			Port:          port,
			Env:           envMap,
		})
		if runErr != nil {
			_ = s.repo.DeleteByUserAndName(ctx, srv.UserID, cleanName)
			return nil, fmt.Errorf("failed to run container for server %q: %w", cleanName, runErr)
		}

		endpoint := cleanEndpoint
		if endpoint == "" {
			endpoint = strings.TrimRight(runRes.TargetURL, "/") + "/mcp"
		}

		if updErr := s.repo.UpdateContainer(ctx, created.ID, runRes.ContainerID, endpoint, domain.ServerStatusRunning); updErr != nil {
			_ = s.dispatcher.StopAndRemove(ctx, runRes.ContainerID)
			_ = s.repo.DeleteByUserAndName(ctx, srv.UserID, cleanName)
			return nil, fmt.Errorf("failed to update container info: %w", updErr)
		}

		created.ContainerID = runRes.ContainerID
		created.Endpoint = endpoint
		created.Status = domain.ServerStatusRunning
		created.UpdatedAt = time.Now()
	} else if cleanEndpoint != "" {
		if updErr := s.repo.UpdateContainer(ctx, created.ID, "", cleanEndpoint, domain.ServerStatusRunning); updErr == nil {
			created.Status = domain.ServerStatusRunning
			created.UpdatedAt = time.Now()
		}
	}

	if s.cache != nil {
		s.cache.InvalidateUser(srv.UserID)
	}

	return created, nil
}

func parsePort(raw string, fallback int) int {
	p, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || p <= 0 || p > 65535 {
		return fallback
	}
	return p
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

func (s *MCPServersService) DeleteServer(
	ctx context.Context,
	userID int64,
	name string,
) error {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return errors.New("server name is required")
	}

	srv, err := s.repo.GetByUserAndName(ctx, userID, cleanName)
	if err != nil {
		return fmt.Errorf("failed to get mcp server: %w", err)
	}

	if srv.ContainerID != "" && s.dispatcher != nil {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()

		if stopErr := s.dispatcher.StopAndRemove(stopCtx, srv.ContainerID); stopErr != nil {
			return fmt.Errorf("failed to stop and remove container %q: %w", srv.ContainerID, stopErr)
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
