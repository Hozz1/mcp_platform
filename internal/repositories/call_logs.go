package repositories

import (
	"context"

	"sprint1/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type CallLogRepo struct {
	db *pgxpool.Pool
}

func NewCallLogRepo(db *pgxpool.Pool) *CallLogRepo {
	return &CallLogRepo{db: db}
}

func (r *CallLogRepo) Create(ctx context.Context, l *domain.CallLog) error {
	query := `
		INSERT INTO call_logs (user_id, api_key_id, server_id, server_name, tool_name, method, status, error_message, duration_ms)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id, created_at`

	return r.db.QueryRow(ctx, query,
		l.UserID, l.APIKeyID, l.ServerID, l.ServerName,
		l.ToolName, l.Method, l.Status, l.ErrorMessage, l.DurationMs,
	).Scan(&l.ID, &l.CreatedAt)
}

func (r *CallLogRepo) ListRecent(ctx context.Context, userID int64, limit int) ([]domain.CallLog, error) {
	query := `
		SELECT id, user_id, api_key_id, server_id, server_name, tool_name, method, status, error_message, duration_ms, created_at
		FROM call_logs
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2`

	rows, err := r.db.Query(ctx, query, userID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[domain.CallLog])
}
