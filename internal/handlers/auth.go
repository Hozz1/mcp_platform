package http

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"sprint1/domain"
	"sprint1/internal/services"
	"strings"
	"time"
)

type registrar interface {
	Register(
		ctx context.Context,
		name string,
		keyLabel string,
		rateLimitPerMin int,
		expiresAt *time.Time,
	) (*services.RegisterResult, error)
}

type AuthHandler struct {
	registrar registrar
}

func NewAuthHandler(registrar registrar) *AuthHandler {
	return &AuthHandler{registrar: registrar}
}

type registerReq struct {
	Name            string     `json:"name"`
	KeyLabel        string     `json:"key_label"`
	RateLimitPerMin int        `json:"rate_limit_per_min"`
	ExpiresAt       *time.Time `json:"expires_at"`
}

type registerResp struct {
	UserID    int64      `json:"user_id"`
	Name      string     `json:"name"`
	KeyID     int64      `json:"key_id"`
	KeyPrefix string     `json:"key_prefix"`
	Token     string     `json:"token"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	var req registerReq
	if err := json.UnmarshalRead(r.Body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if strings.TrimSpace(req.Name) == "" {
		writeErr(w, http.StatusBadRequest, "name is required")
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

	res, err := h.registrar.Register(
		r.Context(),
		req.Name,
		req.KeyLabel,
		req.RateLimitPerMin,
		req.ExpiresAt,
	)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidInput) {
			writeErr(w, http.StatusBadRequest, "invalid registration input")
			return
		}
		writeErr(w, http.StatusInternalServerError, "failed to register user")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.MarshalWrite(w, registerResp{
		UserID:    res.User.ID,
		Name:      res.User.Name,
		KeyID:     res.APIKey.ID,
		KeyPrefix: res.APIKey.KeyPrefix,
		Token:     res.RawToken,
		ExpiresAt: res.APIKey.ExpiresAt,
	})
}
