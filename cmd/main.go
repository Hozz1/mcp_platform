package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"sprint1/internal/cache"
	handlers "sprint1/internal/handlers"
	"sprint1/internal/repositories"
	"sprint1/internal/services"
	postgres "sprint1/internal/storage"
)

const (
	httpAddr        = ":8080"
	dbPath          = "postgres://postgres:admi2222@localhost:5432/mcp_platform?sslmode=disable"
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

	pool, err := postgres.NewClient(&postgres.Config{
		ConnTimeout:     connTimeout,
		DBPath:          dbPath,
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

	memCache := cache.NewCache(keyCacheTTL, serversCacheTTL, routeCacheTTL)

	usersRepo := repositories.NewUserRepo(pool)
	apiKeysRepo := repositories.NewAPIKeysRepository(pool)
	serversRepo := repositories.NewMCPServersRepository(pool)
	logsRepo := repositories.NewCallLogRepo(pool)

	usersSvc := services.NewUserRepo(usersRepo)
	apiKeysSvc := services.NewAPIKeysService(apiKeysRepo, memCache)
	logsSvc := services.NewCallLogsService(logsRepo)
	serversSvc := services.NewMCPServersService(serversRepo, nil, memCache)
	invokeSvc := services.NewGatewayCallService(serversSvc, logsSvc, services.NewFixedWindowLimiter(), nil)
	authSvc := services.NewAuthService(usersSvc, apiKeysSvc)

	authHandler := handlers.NewAuthHandler(authSvc)
	keysHandler := handlers.NewKeysHandler(apiKeysSvc)
	gwHandler := handlers.NewGatewayHandler(serversSvc, logsSvc, invokeSvc, apiKeysSvc)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /register", authHandler.Register)
	mux.Handle("POST /keys", gwHandler.AuthMiddleware(http.HandlerFunc(keysHandler.Create)))
	mux.Handle("POST /servers", gwHandler.AuthMiddleware(http.HandlerFunc(gwHandler.CreateServer)))
	mux.Handle("GET /servers", gwHandler.AuthMiddleware(http.HandlerFunc(gwHandler.ListServers)))
	mux.Handle("DELETE /servers/{name}", gwHandler.AuthMiddleware(http.HandlerFunc(gwHandler.DeleteServer)))
	mux.Handle("GET /logs", gwHandler.AuthMiddleware(http.HandlerFunc(gwHandler.ListLogs)))
	mux.Handle("POST /mcp", gwHandler.AuthMiddleware(http.HandlerFunc(gwHandler.InvokeMCP)))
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
