package domain

import (
	"errors"
	"time"
)

type APIKey struct {
	ID              int64
	UserID          int64
	KeyHash         string
	KeyPrefix       string
	Label           string
	RateLimitPerMin int
	IsActive        bool
	ExpiresAt       *time.Time
	CreatedAt       time.Time
}

func (k *APIKey) IsValid(now time.Time) bool {
	if k == nil || !k.IsActive {
		return false
	}
	if k.ExpiresAt != nil && !now.Before(*k.ExpiresAt) {
		return false
	}
	return true
}

var (
	ErrApiKeyNotFound = errors.New("api key not found")
	ErrAPIKeyInactive = errors.New("api key inactive or expired")
	ErrAPIKeyConflict = errors.New("api key already exists")
	ErrApiKeyConflict = ErrAPIKeyConflict
	ErrInvalidInput   = errors.New("invalid input")
)
