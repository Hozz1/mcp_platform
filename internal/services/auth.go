package services

import (
	"context"
	"fmt"
	"sprint1/domain"
	"strings"
	"time"
)

type userCreator interface {
	Create(ctx context.Context, name string) (*domain.User, error)
}

type apiKeyIssuer interface {
	IssueKey(ctx context.Context, userID int64, label string, rateLimit int, expiresAt *time.Time) (*domain.APIKey, string, error)
}

type AuthService struct {
	users userCreator
	keys  apiKeyIssuer
}

func NewAuthService(users userCreator, keys apiKeyIssuer) *AuthService {
	return &AuthService{
		users: users,
		keys:  keys,
	}
}

type RegisterResult struct {
	User     domain.User
	APIKey   domain.APIKey
	RawToken string
}

func (s *AuthService) Register(
	ctx context.Context,
	name string,
	keyLabel string,
	rateLimitPerMin int,
	expiresAt *time.Time,
) (*RegisterResult, error) {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return nil, fmt.Errorf("register user: %w", domain.ErrInvalidInput)
	}

	cleanLabel := strings.TrimSpace(keyLabel)
	if cleanLabel == "" {
		cleanLabel = "default"
	}

	user, err := s.users.Create(ctx, cleanName)
	if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}

	createdKey, rawToken, err := s.keys.IssueKey(ctx, user.ID, cleanLabel, rateLimitPerMin, expiresAt)
	if err != nil {
		return nil, fmt.Errorf("issue initial api key: %w", err)
	}

	return &RegisterResult{
		User:     *user,
		APIKey:   *createdKey,
		RawToken: rawToken,
	}, nil
}
