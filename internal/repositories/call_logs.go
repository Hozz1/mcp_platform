package repositories

import (
	"context"
	"fmt"

	"sprint1/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type CallLogRepo struct {
	pool *pgxpool.Pool
}

func NewCallLogRepo(pool *pgxpool.Pool) *CallLogRepo {
	return &CallLogRepo{pool: pool}
}

func (r *CallLogRepo) Create(ctx context.Context, entry *domain.CallLog) (*domain.CallLog, error) {
	const query = `
		INSERT INTO call_logs (
			user_id, api_key_id, server_id, server_name, tool_name,
			method, status, error_message, duration_ms
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id, created_at`

	created := *entry
	err := r.pool.QueryRow(
		ctx,
		query,
		entry.UserID,
		entry.APIKeyID,
		entry.ServerID,
		entry.ServerName,
		entry.ToolName,
		entry.Method,
		entry.Status,
		entry.ErrorMessage,
		entry.DurationMs,
	).Scan(&created.ID, &created.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("failed to create call log: %w", err)
	}

	return &created, nil
}

func (r *CallLogRepo) ListRecent(ctx context.Context, userID int64, limit int) ([]domain.CallLog, error) {
	query := `
		SELECT id, user_id, api_key_id, server_id, server_name, tool_name, method, status, error_message, duration_ms, created_at
		FROM call_logs
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2`

	rows, err := r.pool.Query(ctx, query, userID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[domain.CallLog])
}
