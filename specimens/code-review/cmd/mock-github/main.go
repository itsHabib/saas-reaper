// Command mock-github serves a wire-strict local GitHub REST v3 server for proofs.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/githubwire"
)

func main() {
	if err := run(); err != nil {
		slog.Error("mock github stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	addr := strings.TrimSpace(os.Getenv("MOCK_GITHUB_ADDR"))
	if addr == "" {
		addr = "127.0.0.1:19611"
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           githubwire.NewMockServer(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	failures := make(chan error, 1)
	go func() {
		slog.Info("mock github listening", "address", srv.Addr)
		failures <- srv.ListenAndServe()
	}()

	var listenErr error
	select {
	case <-ctx.Done():
	case listenErr = <-failures:
		stop()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shutdownErr := srv.Shutdown(shutdownCtx)
	if errors.Is(listenErr, http.ErrServerClosed) {
		listenErr = nil
	}
	return errors.Join(listenErr, shutdownErr)
}
