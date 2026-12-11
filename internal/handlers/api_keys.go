package http

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"sprint1/domain"
	"sprint1/internal/authlimit"
	"strings"
	"time"
)

type apiKeysIssuer interface {
	IssueKey(ctx context.Context, userID int64, label string, rateLimit int, expiresAt *time.Time) (*domain.APIKey, string, error)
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
