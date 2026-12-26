// Command server runs the MusicBox backend API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/musicbox/hlmb/backend/internal/auth"
	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/db"
	"github.com/musicbox/hlmb/backend/internal/httpapi"
	"github.com/musicbox/hlmb/backend/internal/observability"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "musicbox server: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	logBuffer := observability.NewRingBuffer(1000)
	logger := observability.NewLoggerWithBuffer(os.Stdout, cfg.LogLevel, cfg.LogFormat, logBuffer)
	slog.SetDefault(logger)
	logger.Info("starting MusicBox server", "addr", cfg.HTTPAddr, "log_level", cfg.LogLevel)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	database, err := db.Connect(ctx, cfg.DatabaseURL(), logger)
	if err != nil {
		return err
	}
	// Closed only after HTTP and application services have fully shut down.
	defer database.Close()

	if err := database.Migrate(logger); err != nil {
		return err
	}

	if err := auth.BootstrapInitialAdmin(ctx, database.Pool, cfg, logger); err != nil {
		return fmt.Errorf("bootstrap initial admin: %w", err)
	}

	srv, err := httpapi.NewServer(cfg, logger, database.Pool)
	if err != nil {
		return fmt.Errorf("initialize services: %w", err)
	}
	srv.LogBuffer = logBuffer
	srv.StartedAt = time.Now()
	srv.ScanManager.Start(ctx)
	srv.StartJanitor(ctx)

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           srv.NewRouter(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
		// No global WriteTimeout: long-lived audio streams and WebSockets must not be cut off.
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("HTTP server listening", "addr", cfg.HTTPAddr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	var serveErr error
	select {
	case err := <-errCh:
		serveErr = fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	}
	stop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	// Cancel background scans/transcodes and close WebSockets concurrently with draining HTTP.
	var drainWG sync.WaitGroup
	drainWG.Add(2)
	go func() {
		defer drainWG.Done()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			logger.Warn("HTTP server shutdown did not drain cleanly", "error", err)
		}
	}()
	go func() {
		defer drainWG.Done()
		_ = srv.Shutdown(shutdownCtx)
	}()

	drainDone := make(chan struct{})
	go func() {
		drainWG.Wait()
		close(drainDone)
	}()
	select {
	case <-drainDone:
	case <-shutdownCtx.Done():
	}
	// Ensure any lingering connections are closed and services are stopped BEFORE database.Close() runs.
	_ = httpServer.Close()
	_ = srv.Shutdown(context.Background())
	logger.Info("server stopped")
	return serveErr
}
