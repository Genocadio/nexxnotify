package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"github.com/nexxserve/nexxnotify/internal/auth"
	"github.com/nexxserve/nexxnotify/internal/config"
	db "github.com/nexxserve/nexxnotify/internal/db"
	"github.com/nexxserve/nexxnotify/internal/httpapi"
	"github.com/nexxserve/nexxnotify/internal/notifyconfig"
	"github.com/nexxserve/nexxnotify/internal/provider"
	"github.com/nexxserve/nexxnotify/internal/sends"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("startup failed", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	if err := godotenv.Load(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("load .env: %w", err)
	}
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	if err := cfg.CheckProduction(); err != nil {
		return err
	}
	if cfg.Security.DevMode {
		logger.Warn("NEXXNOTIFY_DEV_MODE is on: callers may be unauthenticated and credentials use a public key; never run this in production")
	}
	reg, err := buildRegistry(cfg)
	if err != nil {
		return err
	}
	logProviders(logger, reg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := prepareDatabase(ctx, logger, cfg.DatabaseURL, reg)
	if err != nil {
		return err
	}
	defer pool.Close()

	box, err := cfg.Security.Box()
	if err != nil {
		return fmt.Errorf("encryption key: %w", err)
	}
	resealed, err := notifyconfig.NewStore(pool, box).Reseal(ctx)
	if err != nil {
		return fmt.Errorf("encrypt stored provider credentials: %w", err)
	}
	logger.Info("provider credentials sealed", "changed", resealed)

	queries := db.New(pool)
	notifier := sends.NewNotifier(queries, cfg.Security.CallbackURL, cfg.Security.CallbackSecrets, logger)
	handler, err := httpapi.NewServer(httpapi.Options{
		Log: logger, Registry: reg, Pool: pool, Box: box,
		DevMode: cfg.Security.DevMode, APIKey: cfg.APIKey, PublicKey: cfg.PublicKey, AllowedIPs: cfg.AllowedIPs, TrustedProxies: cfg.Security.TrustedProxies,
		TwilioStatusURL: cfg.Security.TwilioStatusURL(), TwilioAuthToken: cfg.Twilio.AuthToken,
		NotifyNexxauth: notifier != nil,
	})
	if err != nil {
		return err
	}
	return serve(ctx, logger, cfg.Port, handler, backgroundJobs(queries, notifier))
}

func prepareDatabase(ctx context.Context, logger *slog.Logger, url string, reg *provider.Registry) (*pgxpool.Pool, error) {
	pool, err := connectPool(ctx, url)
	if err != nil {
		return nil, err
	}
	logger.Info("database connected", "url_masked", maskDatabaseURL(url))
	steps := []struct {
		done string
		run  func() error
	}{
		{"migrations applied", func() error { return db.MigrateUp(url) }},
		{"providers seeded", func() error { return seedProviders(ctx, pool, reg) }},
		{"verification flows seeded", func() error { return seedVerificationFlows(ctx, pool) }},
	}
	for _, step := range steps {
		if err := step.run(); err != nil {
			pool.Close()
			return nil, err
		}
		logger.Info(step.done)
	}
	return pool, nil
}

// serve runs the API and the background jobs until ctx is cancelled (SIGINT
// or SIGTERM), then drains requests and stops the jobs.
func serve(ctx context.Context, logger *slog.Logger, port string, handler http.Handler, jobs []job) error {
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	jobsCtx, stopJobs := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		runJobs(jobsCtx, logger, jobs)
	}()
	defer wg.Wait()
	defer stopJobs()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", srv.Addr)
		errCh <- srv.ListenAndServe()
	}()
	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		logger.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

func connectPool(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database URL: %w", err)
	}
	var lastErr error
	for attempt := 1; attempt <= 10; attempt++ {
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			return nil, fmt.Errorf("create pool: %w", err)
		}
		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err = pool.Ping(pingCtx)
		cancel()
		if err == nil {
			return pool, nil
		}
		pool.Close()
		lastErr = err
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
		}
	}
	return nil, fmt.Errorf("database unreachable after retries: %w", lastErr)
}

// sendRetention is how long sends stay queryable; nexxauth follows a send for
// 24 hours.
const sendRetention = 7 * 24 * time.Hour

func backgroundJobs(queries *db.Queries, notifier *sends.Notifier) []job {
	store, tokenIDs := sends.NewStore(queries), auth.NewTokenIDs(queries)
	jobs := []job{
		{name: "prune sends", every: 10 * time.Minute, run: func(ctx context.Context) error {
			_, err := store.Prune(ctx, sendRetention)
			return err
		}},
		{name: "prune token ids", every: 10 * time.Minute, run: func(ctx context.Context) error {
			_, err := tokenIDs.Prune(ctx)
			return err
		}},
	}
	if notifier != nil {
		jobs = append(jobs, job{name: "status callbacks", every: 5 * time.Second, run: func(ctx context.Context) error {
			_, err := notifier.RunOnce(ctx)
			return err
		}})
	}
	return jobs
}
