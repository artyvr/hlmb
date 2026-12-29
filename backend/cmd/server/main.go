// Command server runs the MusicBox backend API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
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

	poolOpts := db.PoolOptions{
		MaxConns:          int32(cfg.DBMaxConns),
		MinConns:          int32(cfg.DBMinConns),
		MaxConnLifetime:   cfg.DBConnMaxLifetime,
		MaxConnIdleTime:   cfg.DBConnMaxIdleTime,
		HealthCheckPeriod: cfg.DBHealthCheckPeriod,
	}
	// On host reboot Docker restarts containers by restart policy (ignoring depends_on),
	// so Postgres may take longer to become ready than backend's first attempt. Retry
	// for up to 60s (respecting SIGTERM via ctx) before failing startup.
	var database *db.DB
	connectDeadline := time.Now().Add(60 * time.Second)
	for attempt := 1; ; attempt++ {
		database, err = db.ConnectWithOptions(ctx, cfg.DatabaseURL(), poolOpts, logger)
		if err == nil {
			break
		}
		if ctx.Err() != nil || time.Now().After(connectDeadline) {
			return fmt.Errorf("connect database after retries: %w", err)
		}
		logger.Warn("database not ready yet, retrying connection", "attempt", attempt, "error", err)
		select {
		case <-ctx.Done():
			return fmt.Errorf("startup canceled while waiting for database: %w", ctx.Err())
		case <-time.After(2 * time.Second):
		}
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

	// Optional loopback-only pprof diagnostic listener (disabled by default).
	var pprofServer *http.Server
	if cfg.PProfAddr != "" {
		pprofLn, lerr := net.Listen("tcp", cfg.PProfAddr)
		if lerr != nil {
			return fmt.Errorf("listen on pprof addr: %w", lerr)
		}
		pprofServer = &http.Server{
			Handler:           observability.NewPProfHandler(),
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       30 * time.Second,
		}
		go func() {
			logger.Info("pprof diagnostic listener started (loopback only)", "addr", pprofLn.Addr().String())
			if err := pprofServer.Serve(pprofLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("pprof listener stopped with error", "error", err)
			}
		}()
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
	if pprofServer != nil {
		drainWG.Add(1)
		go func() {
			defer drainWG.Done()
			_ = pprofServer.Shutdown(shutdownCtx)
		}()
	}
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
	if pprofServer != nil {
		_ = pprofServer.Close()
	}
	_ = srv.Shutdown(context.Background())
	logger.Info("server stopped")
	return serveErr
}
