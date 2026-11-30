package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
)

// Reviewer runs synchronous or asynchronous PR reviews.
type Reviewer interface {
	Review(ctx context.Context, req review.Request) (review.Report, error)
	FetchAndReview(ctx context.Context, req review.Request) (review.Report, error)
}

// ReadStore exposes persisted review runs, threads, and audit events to the read plane.
type ReadStore interface {
	ListReviews(ctx context.Context, repo string, prNumber, limit int) ([]review.Report, error)
	ListThreads(ctx context.Context, scopeKey, repo string, prNumber int, status string) ([]review.ThreadRecord, error)
	ListAudit(ctx context.Context, limit int) ([]review.AuditEvent, error)
}

// Config configures the HTTP server's three distinct authorities and webhook behavior.
type Config struct {
	WebhookSecret string
	AdminToken    string
	ReadToken     string
	AdminActor    string
	WebhookSync   bool
}

// Server dispatches authenticated webhook, management, and read endpoints.
type Server struct {
	reviewer      Reviewer
	reads         ReadStore
	webhookSecret string
	adminToken    string
	readToken     string
	adminActor    string
	webhookSync   bool
	logger        *slog.Logger
	bgCtx         context.Context
	bgCancel      context.CancelFunc
	bgWG          sync.WaitGroup
}

// New constructs the HTTP boundary and rejects missing or collapsed credentials.
func New(reviewer Reviewer, reads ReadStore, cfg Config, logger *slog.Logger) (*Server, error) {
	if reviewer == nil || reads == nil {
		return nil, errors.New("reviewer and read store are required")
	}
	if strings.TrimSpace(cfg.WebhookSecret) == "" || strings.TrimSpace(cfg.AdminToken) == "" || strings.TrimSpace(cfg.ReadToken) == "" {
		return nil, errors.New("webhook secret, admin token, and read token are required")
	}
	if secureEqual(cfg.WebhookSecret, cfg.AdminToken) || secureEqual(cfg.WebhookSecret, cfg.ReadToken) || secureEqual(cfg.AdminToken, cfg.ReadToken) {
		return nil, errors.New("webhook secret, admin token, and read token must be pairwise distinct")
	}
	actor := strings.TrimSpace(cfg.AdminActor)
	if actor == "" {
		actor = "admin"
	}
	if logger == nil {
		logger = slog.Default()
	}
	bgCtx, bgCancel := context.WithCancel(context.Background())
	return &Server{
		reviewer:      reviewer,
		reads:         reads,
		webhookSecret: cfg.WebhookSecret,
		adminToken:    cfg.AdminToken,
		readToken:     cfg.ReadToken,
		adminActor:    actor,
		webhookSync:   cfg.WebhookSync,
		logger:        logger,
		bgCtx:         bgCtx,
		bgCancel:      bgCancel,
	}, nil
}

// Register mounts health, webhook, admin, and read routes on mux.
func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", handleHealth)
	mux.HandleFunc("POST /webhooks/github", s.handleGitHubWebhook)
	mux.HandleFunc("POST /v1/reviews/trigger", s.authorize(s.adminToken, s.handleTriggerReview))
	mux.HandleFunc("GET /v1/reviews", s.authorize(s.readToken, s.handleListReviews))
	mux.HandleFunc("GET /v1/threads", s.authorize(s.readToken, s.handleListThreads))
	mux.HandleFunc("GET /v1/audit", s.authorize(s.readToken, s.handleListAudit))
}

// Shutdown cancels background webhook workers and waits for them to settle before store close.
func (s *Server) Shutdown(ctx context.Context) error {
	s.bgCancel()
	done := make(chan struct{})
	go func() {
		s.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) authorize(token string, next http.HandlerFunc) http.HandlerFunc {
	expected := "Bearer " + token
	return func(w http.ResponseWriter, r *http.Request) {
		if secureEqual(r.Header.Get("Authorization"), expected) {
			next(w, r)
			return
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
	}
}

func secureEqual(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

func writeReviewError(w http.ResponseWriter, err error) {
	if errors.Is(err, review.ErrSuperseded) {
		writeJSON(w, http.StatusConflict, map[string]string{"status": "superseded", "error": err.Error()})
		return
	}
	if errors.Is(err, review.ErrInvalidDiff) || errors.Is(err, review.ErrInvalidInput) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}
