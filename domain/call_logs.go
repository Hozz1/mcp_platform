package domain

import "time"

type CallLog struct {
	ID           int64
	UserID       *int64
	APIKeyID     *int64
	ServerID     *int64
	ServerName   string
	ToolName     string
	Method       string
	Status       string
	ErrorMessage string
	DurationMs   int64
	CreatedAt    time.Time
}
