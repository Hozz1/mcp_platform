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

func (r *APIKeysRepository) ListByUser(
	ctx context.Context,
	userID int64,
) ([]domain.APIKey, error) {
	const query = `
		SELECT
			id, user_id, key_prefix, label,
			rate_limit_per_min, is_active, expires_at, created_at
		FROM api_keys
		WHERE user_id = $1
		ORDER BY created_at DESC`

	rows, err := r.pool.Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list api keys: %w", err)
	}
	defer rows.Close()

	keys := make([]domain.APIKey, 0)

	for rows.Next() {
		var key domain.APIKey

		if err := rows.Scan(
			&key.ID,
			&key.UserID,
			&key.KeyPrefix,
			&key.Label,
			&key.RateLimitPerMin,
			&key.IsActive,
			&key.ExpiresAt,
			&key.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("failed to scan api key: %w", err)
		}

		keys = append(keys, key)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate api keys: %w", err)
	}

	return keys, nil
}

func (r *APIKeysRepository) RevokeByUser(
	ctx context.Context,
	userID int64,
	keyID int64,
) (string, error) {
	const query = `
		UPDATE api_keys
		SET is_active = false
		WHERE id = $1 AND user_id = $2
		RETURNING key_hash`

	var keyHash string

	err := r.pool.QueryRow(ctx, query, keyID, userID).Scan(&keyHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("failed to revoke api key: %w", domain.ErrApiKeyNotFound)
		}

		return "", fmt.Errorf("failed to revoke api key: %w", err)
	}

	return keyHash, nil
}
