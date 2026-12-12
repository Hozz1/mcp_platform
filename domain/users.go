package domain

import (
	"errors"
	"time"
)

type User struct {
	ID        int64
	Name      string
	CreatedAt time.Time
}

var (
	ErrUserNotFound = errors.New("user not found")
	ErrUnauthorized = errors.New("unauthorized")
)
