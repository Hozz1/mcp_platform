package http

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"sprint1/domain"
	"sprint1/internal/services"
	"strconv"
	"strings"
	"time"
)

var validServerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{1,62}$`)

type serversAPI interface {
	CreateServer(ctx context.Context, srv domain.MCPServer) (*domain.MCPServer, error)
	ListServers(ctx context.Context, userID int64) ([]domain.MCPServer, error)
	DeleteServer(ctx context.Context, userID int64, name string) error
}

type logsAPI interface {
	Record(ctx context.Context, entry domain.CallLog)
	ListRecent(ctx context.Context, userID int64, limit int) ([]domain.CallLog, error)
}

type invokeAPI interface {
	Invoke(ctx context.Context, in services.InvokeToolInput) ([]byte, error)
}

type authAPI interface {
	AuthenticateBearer(ctx context.Context, authHeader string) (*domain.APIKey, error)
}

type apiKeyCtxKey struct{}

type GatewayHandler struct {
	servers serversAPI
	logs    logsAPI
	invoke  invokeAPI
	auth    authAPI
}

func NewGatewayHandler(servers serversAPI, logs logsAPI, invoke invokeAPI, auth authAPI) *GatewayHandler {
	return &GatewayHandler{
		servers: servers,
		logs:    logs,
		invoke:  invoke,
		auth:    auth,
	}
}

func (h *GatewayHandler) AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		key, err := h.auth.AuthenticateBearer(r.Context(), r.Header.Get("Authorization"))
		if err != nil {
			h.logs.Record(r.Context(), domain.CallLog{
				Method:       r.Method,
				Status:       "unauthorized",
				ErrorMessage: "invalid or missing api key",
				DurationMs:   time.Since(start).Milliseconds(),
			})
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

func (h *GatewayHandler) CreateServer(w http.ResponseWriter, r *http.Request) {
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

	created, err := h.servers.CreateServer(r.Context(), domain.MCPServer{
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
		writeErr(w, http.StatusInternalServerError, "failed to create server")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.MarshalWrite(w, toServerDTO(*created))
}

func (h *GatewayHandler) ListServers(w http.ResponseWriter, r *http.Request) {
	key, ok := r.Context().Value(apiKeyCtxKey{}).(domain.APIKey)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	list, err := h.servers.ListServers(r.Context(), key.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to list servers")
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

func (h *GatewayHandler) DeleteServer(w http.ResponseWriter, r *http.Request) {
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

	if err := h.servers.DeleteServer(r.Context(), key.UserID, name); err != nil {
		if errors.Is(err, domain.ErrServerNotFound) {
			writeErr(w, http.StatusNotFound, "server not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "failed to delete server")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.MarshalWrite(w, map[string]any{"deleted": name})
}
func (h *GatewayHandler) ListLogs(w http.ResponseWriter, r *http.Request) {
	key, ok := r.Context().Value(apiKeyCtxKey{}).(domain.APIKey)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	limit := 20
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 {
			writeErr(w, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		limit = parsed
	}

	logs, err := h.logs.ListRecent(r.Context(), key.UserID, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to load logs")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.MarshalWrite(w, map[string]any{"logs": logs})
}

type invokeMCPReq struct {
	Method string `json:"method"`
	Tool   string `json:"tool"`
	Params any    `json:"params"`
}

func (h *GatewayHandler) InvokeMCP(w http.ResponseWriter, r *http.Request) {
	key, ok := r.Context().Value(apiKeyCtxKey{}).(domain.APIKey)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req invokeMCPReq
	if err := json.UnmarshalRead(r.Body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.Tool) == "" {
		writeErr(w, http.StatusBadRequest, "tool is required")
		return
	}

	method := strings.TrimSpace(req.Method)
	if method == "" {
		method = "tools/call"
	}

	out, err := h.invoke.Invoke(r.Context(), services.InvokeToolInput{
		UserID:    key.UserID,
		APIKeyID:  key.ID,
		RateLimit: key.RateLimitPerMin,
		Method:    method,
		ToolName:  req.Tool,
		Payload:   req.Params,
	})
	if err != nil {
		if errors.Is(err, services.ErrRateLimited) {
			writeErr(w, http.StatusTooManyRequests, "rate limit exceeded")
			return
		}
		if errors.Is(err, domain.ErrServerNotFound) {
			writeErr(w, http.StatusNotFound, "server or tool not found")
			return
		}
		writeErr(w, http.StatusBadGateway, "upstream mcp error")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func writeErr(w http.ResponseWriter, statusCode int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.MarshalWrite(w, map[string]any{
		"message": msg,
	})
}
