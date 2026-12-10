package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sprint1/domain"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type MCPServersRepository struct {
	pool *pgxpool.Pool
}

func NewMCPServersRepository(pool *pgxpool.Pool) *MCPServersRepository {
	return &MCPServersRepository{pool: pool}
}

func (r *MCPServersRepository) Create(ctx context.Context, srv *domain.MCPServer) (*domain.MCPServer, error) {
	envBytes, err := json.Marshal(srv.EnvJSON)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal env_json: %w", err)
	}
	if len(srv.EnvJSON) == 0 {
		envBytes = []byte("{}")
	}

	const query = `
		INSERT INTO mcp_servers (
			user_id, name, image, endpoint, container_id, env_json, status, rate_limit_per_min
		) VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8)
		RETURNING id, created_at, updated_at`

	created := *srv
	var statusStr string
	err = r.pool.QueryRow(
		ctx,
		query,
		srv.UserID,
		srv.Name,
		srv.Image,
		srv.Endpoint,
		srv.ContainerID,
		envBytes,
		string(srv.Status),
		srv.RateLimitPerMin,
	).Scan(&created.ID, &created.CreatedAt, &created.UpdatedAt)
	if err != nil {
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == pgerrcode.UniqueViolation {
			return nil, fmt.Errorf("failed to create mcp server: %w", domain.ErrServerAlreadyExist)
		}
		return nil, fmt.Errorf("failed to create mcp server: %w", err)
	}

	created.Status = domain.ServerStatus(statusStr)
	if created.Status == "" {
		created.Status = srv.Status
	}
	if created.EnvJSON == nil {
		created.EnvJSON = map[string]string{}
	}

	return &created, nil
}

func (r *MCPServersRepository) GetByUserAndName(ctx context.Context, userID int64, name string) (*domain.MCPServer, error) {
	const query = `
		SELECT
			id, user_id, name, image, endpoint, container_id,
			env_json, status, rate_limit_per_min, created_at, updated_at
		FROM mcp_servers
		WHERE user_id = $1 AND name = $2`

	var s domain.MCPServer
	var statusStr string
	var envRaw []byte

	err := r.pool.QueryRow(ctx, query, userID, name).Scan(
		&s.ID,
		&s.UserID,
		&s.Name,
		&s.Image,
		&s.Endpoint,
		&s.ContainerID,
		&envRaw,
		&statusStr,
		&s.RateLimitPerMin,
		&s.CreatedAt,
		&s.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("failed to get mcp server: %w", domain.ErrServerNotFound)
		}
		return nil, fmt.Errorf("failed to get mcp server: %w", err)
	}

	envMap := make(map[string]string)
	if len(envRaw) > 0 {
		if err := json.Unmarshal(envRaw, &envMap); err != nil {
			return nil, fmt.Errorf("failed to unmarshal env_json: %w", err)
		}
	}

	s.EnvJSON = envMap
	s.Status = domain.ServerStatus(statusStr)
	return &s, nil
}

func (r *MCPServersRepository) UpdateRuntime(ctx context.Context, userID int64, name, containerID, endpoint string, status domain.ServerStatus) (*domain.MCPServer, error) {
	const query = `
		UPDATE mcp_servers
		SET container_id = $1, endpoint = $2, status = $3, updated_at = NOW()
		WHERE user_id = $4 AND name = $5
		RETURNING
			id, user_id, name, image, endpoint, container_id,
			env_json, status, rate_limit_per_min, created_at, updated_at`

	var s domain.MCPServer
	var statusStr string
	var envRaw []byte

	err := r.pool.QueryRow(ctx, query, containerID, endpoint, string(status), userID, name).Scan(
		&s.ID,
		&s.UserID,
		&s.Name,
		&s.Image,
		&s.Endpoint,
		&s.ContainerID,
		&envRaw,
		&statusStr,
		&s.RateLimitPerMin,
		&s.CreatedAt,
		&s.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("failed to update mcp server runtime: %w", domain.ErrServerNotFound)
		}
		return nil, fmt.Errorf("failed to update mcp server runtime: %w", err)
	}

	envMap := make(map[string]string)
	if len(envRaw) > 0 {
		if err := json.Unmarshal(envRaw, &envMap); err != nil {
			return nil, fmt.Errorf("failed to unmarshal env_json: %w", err)
		}
	}

	s.EnvJSON = envMap
	s.Status = domain.ServerStatus(statusStr)
	return &s, nil
}

func (r *MCPServersRepository) ListByUserID(ctx context.Context, userID int64) ([]domain.MCPServer, error) {
	const query = `
		SELECT
			id, user_id, name, image, endpoint, container_id,
			env_json, status, rate_limit_per_min, created_at, updated_at
		FROM mcp_servers
		WHERE user_id = $1
		ORDER BY created_at DESC, id DESC`

	rows, err := r.pool.Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list mcp servers: %w", err)
	}
	defer rows.Close()

	servers := make([]domain.MCPServer, 0)
	for rows.Next() {
		var s domain.MCPServer
		var statusStr string
		var envRaw []byte

		err := rows.Scan(
			&s.ID,
			&s.UserID,
			&s.Name,
			&s.Image,
			&s.Endpoint,
			&s.ContainerID,
			&envRaw,
			&statusStr,
			&s.RateLimitPerMin,
			&s.CreatedAt,
			&s.UpdatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan mcp server: %w", err)
		}

		envMap := make(map[string]string)
		if len(envRaw) > 0 {
			if err := json.Unmarshal(envRaw, &envMap); err != nil {
				return nil, fmt.Errorf("failed to unmarshal env_json: %w", err)
			}
		}

		s.EnvJSON = envMap
		s.Status = domain.ServerStatus(statusStr)
		servers = append(servers, s)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate mcp servers: %w", err)
	}

	return servers, nil
}

func (r *MCPServersRepository) DeleteByUserAndName(ctx context.Context, userID int64, name string) error {
	const query = `DELETE FROM mcp_servers WHERE user_id = $1 AND name = $2`

	tag, err := r.pool.Exec(ctx, query, userID, name)
	if err != nil {
		return fmt.Errorf("failed to delete mcp server: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("failed to delete mcp server: %w", domain.ErrServerNotFound)
	}

	return nil
}
