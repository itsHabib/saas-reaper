package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
)

type triggerReviewRequest struct {
	Repo        string `json:"repo"`
	PRNumber    int    `json:"prNumber"`
	BaseSHA     string `json:"baseSha"`
	HeadSHA     string `json:"headSha"`
	Diff        string `json:"diff"`
	MinSeverity string `json:"minSeverity"`
	Publish     bool   `json:"publish"`
	ForceFull   bool   `json:"forceFull"`
}

func (s *Server) handleTriggerReview(w http.ResponseWriter, r *http.Request) {
	var body triggerReviewRequest
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	req := review.Request{
		ScopeKey:    "pr",
		Repo:        body.Repo,
		PRNumber:    body.PRNumber,
		BaseSHA:     body.BaseSHA,
		HeadSHA:     body.HeadSHA,
		Diff:        body.Diff,
		MinSeverity: body.MinSeverity,
		Actor:       s.adminActor,
		Publish:     body.Publish,
		ForceFull:   body.ForceFull,
	}
	var (
		report review.Report
		err    error
	)
	if strings.TrimSpace(req.HeadSHA) == "" && strings.TrimSpace(req.Diff) == "" {
		report, err = s.reviewer.FetchAndReview(r.Context(), req)
	}
	if strings.TrimSpace(req.HeadSHA) != "" || strings.TrimSpace(req.Diff) != "" {
		report, err = s.reviewer.Review(r.Context(), req)
	}
	if err != nil {
		writeReviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleListReviews(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	prNum := parsePositiveInt(r.URL.Query().Get("pr"))
	limit := parsePositiveInt(r.URL.Query().Get("limit"))
	reviews, err := s.reads.ListReviews(r.Context(), repo, prNum, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list reviews"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reviews": reviews})
}

func (s *Server) handleListThreads(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	prNum := parsePositiveInt(r.URL.Query().Get("pr"))
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	threads, err := s.reads.ListThreads(r.Context(), "pr", repo, prNum, status)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list threads"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"threads": threads})
}

func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	limit := parsePositiveInt(r.URL.Query().Get("limit"))
	events, err := s.reads.ListAudit(r.Context(), limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list audit"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit": events})
}

func parsePositiveInt(raw string) int {
	val, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || val <= 0 {
		return 0
	}
	return val
}
