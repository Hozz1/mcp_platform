package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"sprint1/internal/authlimit"
	"sprint1/internal/cache"
	"sprint1/internal/dockerdisp"
	handlers "sprint1/internal/handlers"
	"sprint1/internal/mcpproxy"
	"sprint1/internal/repositories"
	"sprint1/internal/services"
	postgres "sprint1/internal/storage"
)

const (
	connTimeout     = 5 * time.Second
	minIdleConns    = int32(2)
	maxConns        = int32(20)
	maxConnLifetime = 30 * time.Minute
	maxConnIdleTime = 5 * time.Minute
	keyCacheTTL     = 2 * time.Minute
	serversCacheTTL = 30 * time.Second
	routeCacheTTL   = 30 * time.Second
	shutdownTimeout = 10 * time.Second
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	dsn := os.Getenv("DATABASE_URL")

	pool, err := postgres.NewClient(&postgres.Config{
		ConnTimeout:     connTimeout,
		DBPath:          dsn,
		MinIdleConns:    minIdleConns,
		MaxConns:        maxConns,
		MaxConnLifetime: maxConnLifetime,
		MaxConnIdleTime: maxConnIdleTime,
	})
	if err != nil {
		logger.Error("failed to initialize postgres pool", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	dockerDisp, err := dockerdisp.New(os.Getenv("MCP_NETWORK"))
	if err != nil {
		logger.Error("failed to initialize docker dispatcher", "err", err)
		os.Exit(1)
	}
	defer dockerDisp.Close()

	memCache := cache.NewCache(keyCacheTTL, serversCacheTTL, routeCacheTTL)

	// Repositories
	usersRepo := repositories.NewUserRepo(pool)
	apiKeysRepo := repositories.NewAPIKeysRepository(pool)
	serversRepo := repositories.NewMCPServersRepository(pool)
	callLogRepo := repositories.NewCallLogRepo(pool)

	// Services
	usersSvc := services.NewUserRepo(usersRepo)
	apiKeysSvc := services.NewAPIKeysService(apiKeysRepo, memCache)
	serversSvc := services.NewMCPServersService(serversRepo, memCache, dockerDisp)
	authSvc := services.NewAuthService(usersSvc, apiKeysSvc)

	// HTTP routing
	authHandler := handlers.NewAuthHandler(authSvc)
	keysHandler := handlers.NewKeysHandler(apiKeysSvc)
	serversHandler := handlers.NewServersHandler(serversSvc, apiKeysSvc)
	authMiddleware := authlimit.AuthMiddleware(
		apiKeysSvc.AuthenticateBearer,
	)
	limiter := authlimit.NewMemoryLimiter(time.Minute)
	mcpProxy := mcpproxy.New(apiKeysSvc, serversSvc, memCache, limiter, callLogRepo, 15*time.Second)
	callLogsHandler := handlers.NewCallLogsHandler(callLogRepo)

	mux := http.NewServeMux()

	mux.HandleFunc("POST /register", authHandler.Register)

	mux.Handle(
		"POST /keys",
		authMiddleware(http.HandlerFunc(keysHandler.Create)),
	)
	mux.Handle(
		"GET /keys",
		authMiddleware(http.HandlerFunc(keysHandler.List)),
	)

	mux.Handle(
		"DELETE /keys/{id}",
		authMiddleware(http.HandlerFunc(keysHandler.Revoke)),
	)

	mux.Handle(
		"POST /servers",
		authMiddleware(http.HandlerFunc(serversHandler.Create)),
	)

	mux.Handle(
		"GET /servers",
		authMiddleware(http.HandlerFunc(serversHandler.List)),
	)

	mux.Handle(
		"DELETE /servers/{name}",
		authMiddleware(http.HandlerFunc(serversHandler.Delete)),
	)

	mux.Handle(
		"GET /logs",
		authMiddleware(http.HandlerFunc(callLogsHandler.List)),
	)

	mux.Handle("POST /mcp", mcpProxy)

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		if err := pool.Ping(ctx); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"status": "not_ready",
				"error":  "database unavailable",
			})
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	httpAddr := os.Getenv("PORT")
	if httpAddr == "" {
		httpAddr = "8080"
	}
	if !strings.HasPrefix(httpAddr, ":") {
		httpAddr = ":" + httpAddr
	}
	srv := &http.Server{
		Addr:              httpAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErrCh := make(chan error, 1)
	go func() {
		logger.Info("http server starting", "addr", httpAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrCh <- err
		}
		close(serverErrCh)
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-serverErrCh:
		if err != nil {
			logger.Error("http server failed", "err", err)
			os.Exit(1)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed, forcing close", "err", err)
		if closeErr := srv.Close(); closeErr != nil {
			logger.Error("server close error", "err", closeErr)
		}
		os.Exit(1)
	}

	logger.Info("server stopped cleanly")
}
