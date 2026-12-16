package http

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"sprint1/domain"
	"sprint1/internal/authlimit"
	"strconv"
	"strings"
	"time"
)

type apiKeysIssuer interface {
	IssueKey(ctx context.Context, userID int64, label string, rateLimit int, expiresAt *time.Time) (*domain.APIKey, string, error)
	ListKeys(ctx context.Context, userID int64) ([]domain.APIKey, error)
	RevokeKey(ctx context.Context, userID int64, keyID int64) error
}

type KeysHandler struct {
	issuer apiKeysIssuer
}

func NewKeysHandler(issuer apiKeysIssuer) *KeysHandler {
	return &KeysHandler{issuer: issuer}
}

type createKeyReq struct {
	Label           string     `json:"label"`
	RateLimitPerMin int        `json:"rate_limit_per_min"`
	ExpiresAt       *time.Time `json:"expires_at"`
}

type createKeyResp struct {
	ID              int64      `json:"id"`
	UserID          int64      `json:"user_id"`
	KeyPrefix       string     `json:"key_prefix"`
	Label           string     `json:"label"`
	RateLimitPerMin int        `json:"rate_limit_per_min"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	Token           string     `json:"token"`
}

func (h *KeysHandler) Create(w http.ResponseWriter, r *http.Request) {
	key, ok := authlimit.APIKeyFromContext(r.Context())
	if !ok || key.UserID <= 0 {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req createKeyReq
	if err := json.UnmarshalRead(r.Body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.Label) == "" {
		writeErr(w, http.StatusBadRequest, "label is required")
		return
	}
	if req.RateLimitPerMin < 0 {
		writeErr(w, http.StatusBadRequest, "rate_limit_per_min must be greater than or equal to 0")
		return
	}
	if req.ExpiresAt != nil && !req.ExpiresAt.After(time.Now()) {
		writeErr(w, http.StatusBadRequest, "expires_at must be in the future")
		return
	}

	created, rawToken, err := h.issuer.IssueKey(
		r.Context(),
		key.UserID,
		req.Label,
		req.RateLimitPerMin,
		req.ExpiresAt,
	)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to issue api key")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.MarshalWrite(w, createKeyResp{
		ID:              created.ID,
		UserID:          created.UserID,
		KeyPrefix:       created.KeyPrefix,
		Label:           created.Label,
		RateLimitPerMin: created.RateLimitPerMin,
		ExpiresAt:       created.ExpiresAt,
		Token:           rawToken,
	})
}

type apiKeyListItem struct {
	ID              int64      `json:"id"`
	UserID          int64      `json:"user_id"`
	KeyPrefix       string     `json:"key_prefix"`
	Label           string     `json:"label"`
	RateLimitPerMin int        `json:"rate_limit_per_min"`
	IsActive        bool       `json:"is_active"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}

func (h *KeysHandler) List(w http.ResponseWriter, r *http.Request) {
	key, ok := authlimit.APIKeyFromContext(r.Context())
	if !ok || key.UserID <= 0 {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	keys, err := h.issuer.ListKeys(r.Context(), key.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to list api keys")
		return
	}

	result := make([]apiKeyListItem, 0, len(keys))
	for _, item := range keys {
		result = append(result, apiKeyListItem{
			ID:              item.ID,
			UserID:          item.UserID,
			KeyPrefix:       item.KeyPrefix,
			Label:           item.Label,
			RateLimitPerMin: item.RateLimitPerMin,
			IsActive:        item.IsActive,
			ExpiresAt:       item.ExpiresAt,
			CreatedAt:       item.CreatedAt,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.MarshalWrite(w, result); err != nil {
		return
	}
}

func (h *KeysHandler) Revoke(w http.ResponseWriter, r *http.Request) {
	key, ok := authlimit.APIKeyFromContext(r.Context())
	if !ok || key.UserID <= 0 {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	keyID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || keyID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid api key id")
		return
	}

	err = h.issuer.RevokeKey(r.Context(), key.UserID, keyID)
	if err != nil {
		if errors.Is(err, domain.ErrApiKeyNotFound) {
			writeErr(w, http.StatusNotFound, "api key not found")
			return
		}

		writeErr(w, http.StatusInternalServerError, "failed to revoke api key")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
