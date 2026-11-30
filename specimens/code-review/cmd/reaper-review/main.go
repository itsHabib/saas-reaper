// Command reaper-review runs the customer-owned PR code review appliance.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/api"
	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/githubwire"
	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/passes"
	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/store/sqlite"
	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/studio"
)

func main() {
	if err := run(); err != nil {
		slog.Error("reaper review stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.databasePath), 0o700); err != nil {
		return fmt.Errorf("create review database directory: %w", err)
	}
	store, err := sqlite.Open(cfg.databasePath)
	if err != nil {
		return err
	}
	defer closeStore(store)

	logger := slog.Default()
	var ghClient review.GitHubClient
	if cfg.githubBaseURL != "" {
		ghClient = githubwire.NewClient(cfg.githubBaseURL, cfg.githubToken)
	}
	passRunner := passes.NewRunner(passes.Config{
		BaseURL:   cfg.llmBaseURL,
		APIKey:    cfg.llmAPIKey,
		Model:     cfg.llmModel,
		PassDelay: cfg.passDelay,
	})
	coordinator, err := review.NewCoordinator(store, passRunner, ghClient, logger)
	if err != nil {
		return err
	}
	apiServer, err := api.New(coordinator, store, api.Config{
		WebhookSecret: cfg.webhookSecret,
		AdminToken:    cfg.adminToken,
		ReadToken:     cfg.readToken,
		AdminActor:    cfg.adminActor,
		WebhookSync:   cfg.webhookSync,
	}, logger)
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	apiServer.Register(mux)
	if cfg.enableStudio {
		studioHandler, err := studio.New(coordinator)
		if err != nil {
			return err
		}
		studioHandler.Register(mux)
	}

	return serve(cfg, mux, apiServer, logger)
}

func serve(cfg config, handler http.Handler, apiServer *api.Server, logger *slog.Logger) error {
	httpServer := &http.Server{
		Addr:              cfg.listenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	failures := make(chan error, 1)
	go func() {
		logger.Info("reaper review listening", "address", httpServer.Addr, "studio", cfg.enableStudio, "database", cfg.databasePath)
		failures <- httpServer.ListenAndServe()
	}()

	var listenErr error
	select {
	case <-ctx.Done():
	case listenErr = <-failures:
		stop()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	shutdownErr := errors.Join(
		httpServer.Shutdown(shutdownCtx),
		apiServer.Shutdown(shutdownCtx),
	)
	if errors.Is(listenErr, http.ErrServerClosed) {
		listenErr = nil
	}
	return errors.Join(listenErr, shutdownErr)
}

func closeStore(store *sqlite.Store) {
	if err := store.Close(); err != nil {
		slog.Error("close review store", "error", err)
	}
}
