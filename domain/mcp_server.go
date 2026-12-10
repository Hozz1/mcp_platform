package domain

import (
	"errors"
	"time"
)

type ServerStatus string

const (
	ServerStatusPending ServerStatus = "pending"
	ServerStatusRunning ServerStatus = "running"
	ServerStatusStopped ServerStatus = "stopped"
	ServerStatusError   ServerStatus = "error"
)

type MCPServer struct {
	ID              int64
	UserID          int64
	Name            string
	Image           string
	Endpoint        string
	ContainerID     string
	EnvJSON         map[string]string
	Status          ServerStatus
	RateLimitPerMin int
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

var (
	ErrServerNotFound     = errors.New("mcp server not found")
	ErrServerAlreadyExist = errors.New("mcp server already exists")
)
