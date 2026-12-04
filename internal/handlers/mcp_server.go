package http

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"sprint1/domain"
	"strings"
	"time"
)

var validServerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{1,62}$`)

type serversService interface {
	CreateServer(ctx context.Context, srv domain.MCPServer) (*domain.MCPServer, error)
	ListServers(ctx context.Context, userID int64) ([]domain.MCPServer, error)
	DeleteServer(ctx context.Context, userID int64, name string) error
}

type authProvider interface {
	AuthenticateBearer(ctx context.Context, authHeader string) (*domain.APIKey, error)
}

type apiKeyCtxKey struct{}

type ServersHandler struct {
	service serversService
	auth    authProvider
}

func NewServersHandler(service serversService, auth authProvider) *ServersHandler {
	return &ServersHandler{service: service, auth: auth}
}

func (h *ServersHandler) AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, err := h.auth.AuthenticateBearer(r.Context(), r.Header.Get("Authorization"))
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "invalid or missing api key")
			return
		}
		ctx := context.WithValue(r.Context(), apiKeyCtxKey{}, *key)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type createServerReq struct {
	Name            string            `json:"name"`
	Image           string            `json:"image"`
	Endpoint        string            `json:"endpoint"`
	Env             map[string]string `json:"env"`
	RateLimitPerMin int               `json:"rate_limit_per_min"`
}

func validateCreateServerReq(req createServerReq) string {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return "name is required"
	}
	if !validServerName.MatchString(name) {
		return "name must be 2..63 chars and contain only letters, digits, '_' or '-'"
	}

	image := strings.TrimSpace(req.Image)
	endpoint := strings.TrimSpace(req.Endpoint)
	if image == "" && endpoint == "" {
		return "either image or endpoint must be provided"
	}
	if endpoint != "" {
		parsed, err := url.ParseRequestURI(endpoint)
		if err != nil || parsed.Host == "" {
			return "endpoint must be a valid url"
		}
	}

	if req.RateLimitPerMin < 0 {
		return "rate_limit_per_min must be greater than or equal to 0"
	}

	for k := range req.Env {
		if strings.TrimSpace(k) == "" {
			return "env keys must not be empty"
		}
	}

	return ""
}

type serverDTO struct {
	ID              int64               `json:"id"`
	UserID          int64               `json:"user_id"`
	Name            string              `json:"name"`
	Image           string              `json:"image"`
	Endpoint        string              `json:"endpoint"`
	ContainerID     string              `json:"container_id"`
	Env             map[string]string   `json:"env"`
	Status          domain.ServerStatus `json:"status"`
	RateLimitPerMin int                 `json:"rate_limit_per_min"`
	CreatedAt       time.Time           `json:"created_at"`
	UpdatedAt       time.Time           `json:"updated_at"`
}

func toServerDTO(s domain.MCPServer) serverDTO {
	return serverDTO{
		ID:              s.ID,
		UserID:          s.UserID,
		Name:            s.Name,
		Image:           s.Image,
		Endpoint:        s.Endpoint,
		ContainerID:     s.ContainerID,
		Env:             s.EnvJSON,
		Status:          s.Status,
		RateLimitPerMin: s.RateLimitPerMin,
		CreatedAt:       s.CreatedAt,
		UpdatedAt:       s.UpdatedAt,
	}
}

func (h *ServersHandler) Create(w http.ResponseWriter, r *http.Request) {
	key, ok := r.Context().Value(apiKeyCtxKey{}).(domain.APIKey)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req createServerReq
	if err := json.UnmarshalRead(r.Body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if msg := validateCreateServerReq(req); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}

	created, err := h.service.CreateServer(r.Context(), domain.MCPServer{
		UserID:          key.UserID,
		Name:            req.Name,
		Image:           req.Image,
		Endpoint:        req.Endpoint,
		EnvJSON:         req.Env,
		RateLimitPerMin: req.RateLimitPerMin,
	})
	if err != nil {
		if errors.Is(err, domain.ErrServerAlreadyExist) {
			writeErr(w, http.StatusConflict, "server with this name already exists")
			return
		}
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.MarshalWrite(w, toServerDTO(*created))
}

func (h *ServersHandler) List(w http.ResponseWriter, r *http.Request) {
	key, ok := r.Context().Value(apiKeyCtxKey{}).(domain.APIKey)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	list, err := h.service.ListServers(r.Context(), key.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}

	items := make([]serverDTO, 0, len(list))
	for _, s := range list {
		items = append(items, toServerDTO(s))
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.MarshalWrite(w, map[string]any{"servers": items})
}

func (h *ServersHandler) Delete(w http.ResponseWriter, r *http.Request) {
	key, ok := r.Context().Value(apiKeyCtxKey{}).(domain.APIKey)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeErr(w, http.StatusBadRequest, "server name is required")
		return
	}

	if err := h.service.DeleteServer(r.Context(), key.UserID, name); err != nil {
		if errors.Is(err, domain.ErrServerNotFound) {
			writeErr(w, http.StatusNotFound, "server not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func writeErr(w http.ResponseWriter, statusCode int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.MarshalWrite(w, map[string]any{
		"message": msg,
	})
}
