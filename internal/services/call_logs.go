package services

import (
	"context"
	"fmt"
	"sprint1/domain"
)

type callLogsRepository interface {
	Create(ctx context.Context, entry *domain.CallLog) (*domain.CallLog, error)
	ListRecent(ctx context.Context, userID int64, limit int) ([]domain.CallLog, error)
}

type CallLogsService struct {
	repo callLogsRepository
}

func NewCallLogsService(repo callLogsRepository) *CallLogsService {
	return &CallLogsService{repo: repo}
}

func (s *CallLogsService) Record(ctx context.Context, entry domain.CallLog) {
	if s == nil || s.repo == nil {
		return
	}
	_, _ = s.repo.Create(ctx, &entry)
}

func (s *CallLogsService) ListRecent(ctx context.Context, userID int64, limit int) ([]domain.CallLog, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	list, err := s.repo.ListRecent(ctx, userID, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to list recent logs: %w", err)
	}
	return list, nil
}
