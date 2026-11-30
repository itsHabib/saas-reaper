// Package studio serves the opt-in light-mode PR Review & Cost-Reaper Studio HTTP surface.
package studio

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
)

//go:embed ui.html
var uiHTML []byte

//go:embed presets.json
var presetsJSON []byte

// Analyzer runs the review pipeline for interactive Studio sessions.
type Analyzer interface {
	Review(ctx context.Context, req review.Request) (review.Report, error)
}

type analyzeRequest struct {
	SessionID    string `json:"sessionId"`
	Repo         string `json:"repo"`
	PRNumber     int    `json:"prNumber"`
	HeadSHA      string `json:"headSha"`
	MinSeverity  string `json:"minSeverity"`
	ResetSession bool   `json:"resetSession"`
	Diff         string `json:"diff"`
}

// Handler serves the embedded Studio HTML, presets catalog, and interactive /studio/api/analyze.
type Handler struct {
	analyzer Analyzer
}

// New constructs a Studio HTTP handler backed by analyzer.
func New(analyzer Analyzer) (*Handler, error) {
	if analyzer == nil {
		return nil, errors.New("studio analyzer is required")
	}
	return &Handler{analyzer: analyzer}, nil
}

// Register mounts Studio routes on mux only when REAPER_ENABLE_STUDIO=1.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", h.handleUI)
	mux.HandleFunc("GET /favicon.ico", h.handleFavicon)
	mux.HandleFunc("GET /studio/api/presets", h.handlePresets)
	mux.HandleFunc("POST /studio/api/analyze", h.handleAnalyze)
}

func (h *Handler) handleFavicon(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "image/svg+xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#d94e28"/><text x="16" y="22" text-anchor="middle" font-family="Georgia,serif" font-size="18" font-weight="bold" fill="#faf9f5">R</text></svg>`))
}

func (h *Handler) handleUI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(uiHTML)
}

func (h *Handler) handlePresets(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(presetsJSON)
}

func (h *Handler) handleAnalyze(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		writeStudioError(w, http.StatusBadRequest, "unable to read request body")
		return
	}
	var req analyzeRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeStudioError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if strings.TrimSpace(req.Diff) == "" {
		writeStudioError(w, http.StatusBadRequest, "unified diff payload is required")
		return
	}
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		sessionID = "studio-default"
	}
	repo := strings.TrimSpace(req.Repo)
	if repo == "" {
		repo = "acme/studio-preview"
	}
	prNum := req.PRNumber
	if prNum <= 0 {
		prNum = 1
	}
	headSHA := strings.TrimSpace(req.HeadSHA)
	if headSHA == "" {
		headSHA = "studio-head"
	}
	report, err := h.analyzer.Review(r.Context(), review.Request{
		ScopeKey:    "studio:" + sessionID,
		Repo:        repo,
		PRNumber:    prNum,
		HeadSHA:     headSHA,
		Diff:        req.Diff,
		MinSeverity: req.MinSeverity,
		Actor:       "studio:" + sessionID,
		Publish:     false,
		ResetBefore: req.ResetSession,
	})
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, review.ErrInvalidDiff) || errors.Is(err, review.ErrInvalidInput) {
			status = http.StatusBadRequest
		}
		writeStudioError(w, status, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(report)
}

func writeStudioError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
