package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
)

type webhookPullRequestEvent struct {
	Action      string `json:"action"`
	PullRequest struct {
		Number int `json:"number"`
		Base   struct {
			SHA string `json:"sha"`
		} `json:"base"`
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	} `json:"pull_request"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}

type webhookIssueCommentEvent struct {
	Action string `json:"action"`
	Issue  struct {
		Number      int             `json:"number"`
		PullRequest json.RawMessage `json:"pull_request"`
	} `json:"issue"`
	Comment struct {
		Body string `json:"body"`
	} `json:"comment"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}

func (s *Server) handleGitHubWebhook(w http.ResponseWriter, r *http.Request) {
	payload, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unable to read webhook body"})
		return
	}
	if !review.VerifyWebhookSignature(s.webhookSecret, payload, r.Header.Get("X-Hub-Signature-256")) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid webhook signature"})
		return
	}

	event := r.Header.Get("X-GitHub-Event")
	switch event {
	case "ping":
		writeJSON(w, http.StatusOK, map[string]string{"status": "pong"})
	case "pull_request":
		s.handlePullRequestEvent(w, r, payload)
	case "issue_comment":
		s.handleIssueCommentEvent(w, r, payload)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
	}
}

func (s *Server) handlePullRequestEvent(w http.ResponseWriter, r *http.Request, payload []byte) {
	var evt webhookPullRequestEvent
	if err := json.Unmarshal(payload, &evt); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid pull_request payload"})
		return
	}
	if evt.Action != "opened" && evt.Action != "synchronize" && evt.Action != "reopened" {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}
	req := review.Request{
		ScopeKey: "pr",
		Repo:     evt.Repository.FullName,
		PRNumber: evt.PullRequest.Number,
		BaseSHA:  evt.PullRequest.Base.SHA,
		HeadSHA:  evt.PullRequest.Head.SHA,
		Actor:    "webhook:github",
		Publish:  true,
	}
	s.dispatchWebhookReview(w, r, req, false)
}

func (s *Server) handleIssueCommentEvent(w http.ResponseWriter, r *http.Request, payload []byte) {
	var evt webhookIssueCommentEvent
	if err := json.Unmarshal(payload, &evt); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid issue_comment payload"})
		return
	}
	if evt.Action != "created" || len(evt.Issue.PullRequest) == 0 || string(evt.Issue.PullRequest) == "null" {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}
	if !review.HasReviewCommand(evt.Comment.Body) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}
	req := review.Request{
		ScopeKey: "pr",
		Repo:     evt.Repository.FullName,
		PRNumber: evt.Issue.Number,
		Actor:    "webhook:github",
		Publish:  true,
	}
	s.dispatchWebhookReview(w, r, req, true)
}

func (s *Server) dispatchWebhookReview(w http.ResponseWriter, r *http.Request, req review.Request, fetchMeta bool) {
	waitSync := s.webhookSync || r.Header.Get("X-Reaper-Wait") == "1"
	if waitSync {
		var (
			report review.Report
			err    error
		)
		if fetchMeta {
			report, err = s.reviewer.FetchAndReview(r.Context(), req)
		}
		if !fetchMeta {
			report, err = s.reviewer.Review(r.Context(), req)
		}
		if err != nil {
			writeReviewError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, report)
		return
	}

	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		var err error
		if fetchMeta {
			_, err = s.reviewer.FetchAndReview(s.bgCtx, req)
		}
		if !fetchMeta {
			_, err = s.reviewer.Review(s.bgCtx, req)
		}
		if err != nil && !errors.Is(err, review.ErrSuperseded) {
			s.logger.Error("async webhook review failed", "repo", req.Repo, "pr", req.PRNumber, "headSha", req.HeadSHA, "error", err)
		}
	}()

	writeJSON(w, http.StatusAccepted, map[string]any{
		"status":   "accepted",
		"repo":     req.Repo,
		"prNumber": req.PRNumber,
		"headSha":  req.HeadSHA,
	})
}
