
package http

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"strconv"
	"time"

	"sprint1/domain"
	"sprint1/internal/authlimit"
)

type callLogsRepository interface {
	ListRecent(
		ctx context.Context,
		userID int64,
		limit int,
	) ([]domain.CallLog, error)
}

type CallLogsHandler struct {
	repo callLogsRepository
}

func NewCallLogsHandler(
	repo callLogsRepository,
) *CallLogsHandler {
	return &CallLogsHandler{
		repo: repo,
	}
}
type callLogDTO struct {
	ID           int64      `json:"id"`
	UserID       *int64     `json:"user_id"`
	APIKeyID     *int64     `json:"api_key_id"`
	ServerID     *int64     `json:"server_id"`
	ServerName   string     `json:"server_name"`
	ToolName     string     `json:"tool_name"`
	Method       string     `json:"method"`
	Status       string     `json:"status"`
	ErrorMessage string     `json:"error_message"`
	DurationMs   int64      `json:"duration_ms"`
	CreatedAt    time.Time  `json:"created_at"`
}

func (h *CallLogsHandler) List(
	w http.ResponseWriter,
	r *http.Request,
) {
	// получили ключ
	key, ok := authlimit.APIKeyFromContext(r.Context())
	if !ok || key.UserID <= 0 {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	limit := 20 // лимит по умолчанию

	rawLimit := r.URL.Query().Get("limit")

	if rawLimit != "" {
		parsedLimit, err := strconv.Atoi(rawLimit)
		if err != nil || parsedLimit <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid limit")
			return
		}

		limit = parsedLimit // перезаписываем лимит,если его все таки передали
	}

	if limit > 100 {
		limit = 100 // макс лимит
	}

	logs, err := h.repo.ListRecent(
		r.Context(),
		key.UserID,
		limit,
	)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to get logs")
		return
	}

	items := make([]callLogDTO, 0, len(logs))

	for _, l := range logs {
		items = append(items, callLogDTO{
			ID:           l.ID,
			UserID:       l.UserID,
			APIKeyID:     l.APIKeyID,
			ServerID:     l.ServerID,
			ServerName:   l.ServerName,
			ToolName:     l.ToolName,
			Method:       l.Method,
			Status:       l.Status,
			ErrorMessage: l.ErrorMessage,
			DurationMs:   l.DurationMs,
			CreatedAt:    l.CreatedAt,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	_ = json.MarshalWrite(w, map[string]any{
		"logs": items, // возвравт логов
	})
}
