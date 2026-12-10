package repositories

import (
	"context"
	"errors"
	"fmt"
	"sprint1/domain"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type APIKeysRepository struct {
	pool *pgxpool.Pool
}

func NewAPIKeysRepository(pool *pgxpool.Pool) *APIKeysRepository {
	return &APIKeysRepository{pool: pool}
}

func (r *APIKeysRepository) Create(ctx context.Context, key *domain.APIKey) (*domain.APIKey, error) {
	const query = `
		INSERT INTO api_keys (
			user_id, key_hash, key_prefix, label, rate_limit_per_min, is_active, expires_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, created_at`

	created := *key
	err := r.pool.QueryRow(
		ctx,
		query,
		key.UserID,
		key.KeyHash,
		key.KeyPrefix,
		key.Label,
		key.RateLimitPerMin,
		key.IsActive,
		key.ExpiresAt,
	).Scan(&created.ID, &created.CreatedAt)
	if err != nil {
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == pgerrcode.UniqueViolation {
			return nil, fmt.Errorf("failed to create api key: %w", domain.ErrApiKeyConflict)
		}
		return nil, fmt.Errorf("failed to create api key: %w", err)
	}

	return &created, nil
}

func (r *APIKeysRepository) FindByKeyHash(ctx context.Context, keyHash string) (*domain.APIKey, error) {
	const query = `
		SELECT
			id, user_id, key_hash, key_prefix, label,
			rate_limit_per_min, is_active, expires_at, created_at
		FROM api_keys
		WHERE key_hash = $1`

	var k domain.APIKey
	err := r.pool.QueryRow(ctx, query, keyHash).Scan(
		&k.ID,
		&k.UserID,
		&k.KeyHash,
		&k.KeyPrefix,
		&k.Label,
		&k.RateLimitPerMin,
		&k.IsActive,
		&k.ExpiresAt,
		&k.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("failed to find api key: %w", domain.ErrApiKeyNotFound)
		}
		return nil, fmt.Errorf("failed to find api key: %w", err)
	}

	return &k, nil
}
