package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sprint1/domain"
	"strings"
	"time"
)

const apiKeyPrefix = "mcp_live_"

type apiKeysRepository interface {
	Create(ctx context.Context, key *domain.APIKey) (*domain.APIKey, error)
	FindByKeyHash(ctx context.Context, keyHash string) (*domain.APIKey, error)
	ListByUser(ctx context.Context, userID int64) ([]domain.APIKey, error)
	RevokeByUser(ctx context.Context, userID int64, keyID int64) (string, error)
}

type apiKeysCache interface {
	GetAPIKey(hash string) (domain.APIKey, bool)
	SetAPIKey(hash string, k domain.APIKey)
	DeleteAPIKey(hash string)
}

type APIKeysService struct {
	repo  apiKeysRepository
	cache apiKeysCache
}

func NewAPIKeysService(repo apiKeysRepository, cache apiKeysCache) *APIKeysService {
	return &APIKeysService{repo: repo, cache: cache}
}

func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (s *APIKeysService) IssueKey(ctx context.Context, userID int64, label string, rateLimit int, expiresAt *time.Time) (*domain.APIKey, string, error) {
	if userID <= 0 {
		return nil, "", errors.New("invalid user id")
	}
	if rateLimit <= 0 {
		rateLimit = 60
	}

	rawBytes := make([]byte, 24)
	if _, err := rand.Read(rawBytes); err != nil {
		return nil, "", fmt.Errorf("failed to generate key bytes: %w", err)
	}

	rawToken := apiKeyPrefix + hex.EncodeToString(rawBytes)
	hash := HashToken(rawToken)
	prefix := rawToken[:16]

	created, err := s.repo.Create(ctx, &domain.APIKey{
		UserID:          userID,
		KeyHash:         hash,
		KeyPrefix:       prefix,
		Label:           strings.TrimSpace(label),
		RateLimitPerMin: rateLimit,
		IsActive:        true,
		ExpiresAt:       expiresAt,
	})
	if err != nil {
		return nil, "", fmt.Errorf("failed to issue api key: %w", err)
	}

	if s.cache != nil {
		s.cache.SetAPIKey(hash, *created)
	}

	return created, rawToken, nil
}

func (s *APIKeysService) FindByKeyHash(ctx context.Context, keyHash string) (*domain.APIKey, error) {
	if keyHash == "" {
		return nil, fmt.Errorf("failed to find api key: %w", domain.ErrUnauthorized)
	}

	now := time.Now()

	if s.cache != nil {
		if cached, ok := s.cache.GetAPIKey(keyHash); ok {
			if !cached.IsValid(now) {
				s.cache.DeleteAPIKey(keyHash)
				return nil, fmt.Errorf("failed to validate api key: %w", domain.ErrAPIKeyInactive)
			}
			return &cached, nil
		}
	}

	key, err := s.repo.FindByKeyHash(ctx, keyHash)
	if err != nil {
		return nil, fmt.Errorf("failed to find api key: %w", err)
	}

	if !key.IsValid(now) {
		return nil, fmt.Errorf("failed to validate api key: %w", domain.ErrAPIKeyInactive)
	}

	if s.cache != nil {
		s.cache.SetAPIKey(keyHash, *key)
	}

	return key, nil
}

func (s *APIKeysService) AuthenticateBearer(ctx context.Context, authHeader string) (*domain.APIKey, error) {
	rawToken, ok := strings.CutPrefix(strings.TrimSpace(authHeader), "Bearer ")
	if !ok || strings.TrimSpace(rawToken) == "" {
		return nil, fmt.Errorf("missing bearer token: %w", domain.ErrUnauthorized)
	}

	key, err := s.FindByKeyHash(ctx, HashToken(strings.TrimSpace(rawToken)))
	if err != nil {
		return nil, fmt.Errorf("invalid bearer token: %w", domain.ErrUnauthorized)
	}

	return key, nil
}

func (s *APIKeysService) ListKeys(
	ctx context.Context,
	userID int64,
) ([]domain.APIKey, error) {
	if userID <= 0 {
		return nil, errors.New("invalid user id")
	}

	keys, err := s.repo.ListByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list api keys: %w", err)
	}

	return keys, nil
}

func (s *APIKeysService) RevokeKey(
	ctx context.Context,
	userID int64,
	keyID int64,
) error {
	if userID <= 0 {
		return errors.New("invalid user id")
	}
	if keyID <= 0 {
		return errors.New("invalid api key id")
	}

	keyHash, err := s.repo.RevokeByUser(ctx, userID, keyID)
	if err != nil {
		return fmt.Errorf("failed to revoke api key: %w", err)
	}

	if s.cache != nil {
		s.cache.DeleteAPIKey(keyHash)
	}

	return nil
}
