package githubwire

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
)

// SeedPullRequestInput seeds or updates a pull request inside the wire-strict mock server.
type SeedPullRequestInput struct {
	Repo     string `json:"repo"`
	PRNumber int    `json:"prNumber"`
	Title    string `json:"title"`
	BaseSHA  string `json:"baseSha"`
	HeadSHA  string `json:"headSha"`
	Diff     string `json:"diff"`
}

// RecordedReview stores a review accepted by the mock GitHub server.
type RecordedReview struct {
	ID       int64                        `json:"id"`
	CommitID string                       `json:"commitId"`
	Event    string                       `json:"event"`
	Body     string                       `json:"body"`
	Comments []review.GitHubReviewComment `json:"comments"`
}

// RecordedComment stores an issue comment posted to the mock GitHub server.
type RecordedComment struct {
	ID   int64  `json:"id"`
	Body string `json:"body"`
}

// MockPRState exposes stored PR state, accepted reviews, and 422 rejections for assertions.
type MockPRState struct {
	Repo          string            `json:"repo"`
	PRNumber      int               `json:"prNumber"`
	Title         string            `json:"title"`
	BaseSHA       string            `json:"baseSha"`
	HeadSHA       string            `json:"headSha"`
	Diff          string            `json:"diff"`
	Reviews       []RecordedReview  `json:"reviews"`
	IssueComments []RecordedComment `json:"issueComments"`
	Rejected422   []string          `json:"rejected422"`
}

type validationErrorBody struct {
	Message string                  `json:"message"`
	Errors  []validationErrorDetail `json:"errors"`
}

type validationErrorDetail struct {
	Resource string `json:"resource"`
	Code     string `json:"code"`
	Field    string `json:"field"`
	Message  string `json:"message"`
}

// MockServer implements GitHub PR, diff, review, and comment endpoints with strict 422 checks.
type MockServer struct {
	mu     sync.RWMutex
	pulls  map[string]*MockPRState
	nextID int64
	mux    *http.ServeMux
}

// NewMockServer creates a wire-strict local GitHub REST v3 mock server.
func NewMockServer() *MockServer {
	srv := &MockServer{
		pulls: make(map[string]*MockPRState),
		mux:   http.NewServeMux(),
	}
	srv.mux.HandleFunc("GET /healthz", srv.handleHealth)
	srv.mux.HandleFunc("POST /_mock/pulls", srv.handleSeedPull)
	srv.mux.HandleFunc("GET /_mock/state", srv.handleGetState)
	srv.mux.HandleFunc("GET /repos/{owner}/{repo}/pulls/{number}", srv.handleGetPull)
	srv.mux.HandleFunc("POST /repos/{owner}/{repo}/pulls/{number}/reviews", srv.handleSubmitReview)
	srv.mux.HandleFunc("POST /repos/{owner}/{repo}/issues/{number}/comments", srv.handlePostComment)
	return srv
}

// ServeHTTP dispatches HTTP requests to the mock GitHub router.
func (s *MockServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *MockServer) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeMockJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *MockServer) handleSeedPull(w http.ResponseWriter, r *http.Request) {
	var input SeedPullRequestInput
	if err := decodeMockJSON(r, &input); err != nil {
		writeMockJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(input.Repo) == "" || input.PRNumber <= 0 || strings.TrimSpace(input.HeadSHA) == "" {
		writeMockJSON(w, http.StatusBadRequest, map[string]string{"error": "repo, prNumber, and headSha are required"})
		return
	}
	key := mockKey(input.Repo, input.PRNumber)
	s.mu.Lock()
	existing, exists := s.pulls[key]
	if !exists {
		existing = &MockPRState{
			Repo:          input.Repo,
			PRNumber:      input.PRNumber,
			Reviews:       []RecordedReview{},
			IssueComments: []RecordedComment{},
			Rejected422:   []string{},
		}
		s.pulls[key] = existing
	}
	if input.Title != "" {
		existing.Title = input.Title
	}
	if input.BaseSHA != "" {
		existing.BaseSHA = input.BaseSHA
	}
	existing.HeadSHA = input.HeadSHA
	existing.Diff = input.Diff
	snapshot := cloneMockState(existing)
	s.mu.Unlock()

	writeMockJSON(w, http.StatusOK, snapshot)
}

func (s *MockServer) handleGetState(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	prNum, err := strconv.Atoi(r.URL.Query().Get("pr"))
	if repo == "" || err != nil || prNum <= 0 {
		writeMockJSON(w, http.StatusBadRequest, map[string]string{"error": "repo and numeric pr query params are required"})
		return
	}
	s.mu.RLock()
	state, ok := s.pulls[mockKey(repo, prNum)]
	var snapshot MockPRState
	if ok {
		snapshot = cloneMockState(state)
	}
	s.mu.RUnlock()
	if !ok {
		writeMockJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	writeMockJSON(w, http.StatusOK, snapshot)
}

func (s *MockServer) handleGetPull(w http.ResponseWriter, r *http.Request) {
	repo := r.PathValue("owner") + "/" + r.PathValue("repo")
	prNum, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || prNum <= 0 {
		writeMockJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid pull request number"})
		return
	}
	s.mu.RLock()
	state, ok := s.pulls[mockKey(repo, prNum)]
	var snapshot MockPRState
	if ok {
		snapshot = cloneMockState(state)
	}
	s.mu.RUnlock()
	if !ok {
		writeMockJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "application/vnd.github.v3.diff") {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, snapshot.Diff)
		return
	}
	writeMockJSON(w, http.StatusOK, pullRequestResponse{
		Number: snapshot.PRNumber,
		Title:  snapshot.Title,
		Base:   gitRefField{SHA: snapshot.BaseSHA},
		Head:   gitRefField{SHA: snapshot.HeadSHA},
	})
}

func (s *MockServer) handleSubmitReview(w http.ResponseWriter, r *http.Request) {
	repo := r.PathValue("owner") + "/" + r.PathValue("repo")
	prNum, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || prNum <= 0 {
		writeMockJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid pull request number"})
		return
	}
	var req submitReviewRequest
	if err := decodeMockJSON(r, &req); err != nil {
		writeMockJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.pulls[mockKey(repo, prNum)]
	if !ok {
		writeMockJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	if invalidMsg, rejected := validateReviewComments(state.Diff, req.Comments); rejected {
		state.Rejected422 = append(state.Rejected422, invalidMsg)
		writeMockJSON(w, http.StatusUnprocessableEntity, validationErrorBody{
			Message: "Validation Failed",
			Errors: []validationErrorDetail{
				{
					Resource: "PullRequestReviewComment",
					Code:     "invalid",
					Field:    "line",
					Message:  invalidMsg,
				},
			},
		})
		return
	}
	s.nextID++
	recorded := RecordedReview{
		ID:       s.nextID,
		CommitID: req.CommitID,
		Event:    req.Event,
		Body:     req.Body,
		Comments: append([]review.GitHubReviewComment(nil), req.Comments...),
	}
	state.Reviews = append(state.Reviews, recorded)
	writeMockJSON(w, http.StatusOK, map[string]any{"id": recorded.ID, "state": req.Event})
}

func (s *MockServer) handlePostComment(w http.ResponseWriter, r *http.Request) {
	repo := r.PathValue("owner") + "/" + r.PathValue("repo")
	prNum, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || prNum <= 0 {
		writeMockJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid pull request number"})
		return
	}
	var req issueCommentRequest
	if err := decodeMockJSON(r, &req); err != nil {
		writeMockJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.pulls[mockKey(repo, prNum)]
	if !ok {
		writeMockJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	s.nextID++
	recorded := RecordedComment{ID: s.nextID, Body: req.Body}
	state.IssueComments = append(state.IssueComments, recorded)
	writeMockJSON(w, http.StatusCreated, recorded)
}

func validateReviewComments(rawDiff string, comments []review.GitHubReviewComment) (string, bool) {
	if len(comments) == 0 {
		return "", false
	}
	parsed, err := review.ParseDiff(rawDiff)
	if err != nil {
		return fmt.Sprintf("unable to parse diff for review validation: %v", err), true
	}
	for _, comment := range comments {
		if comment.Side != "RIGHT" && comment.Side != "LEFT" {
			return fmt.Sprintf("invalid side %q on %s:%d", comment.Side, comment.Path, comment.Line), true
		}
		coord := review.ResolveCoordinate(parsed, comment.Path, comment.Side, comment.StartLine, comment.Line)
		if !coord.InHunk {
			return fmt.Sprintf("line %d in %s (%s) is outside pull request diff hunks", comment.Line, comment.Path, comment.Side), true
		}
		if coord.Clamped {
			return fmt.Sprintf("start_line %d..%d in %s crosses hunk boundaries", comment.StartLine, comment.Line, comment.Path), true
		}
	}
	return "", false
}

func mockKey(repo string, pr int) string {
	return fmt.Sprintf("%s#%d", repo, pr)
}

func cloneMockState(src *MockPRState) MockPRState {
	out := *src
	out.Reviews = append([]RecordedReview(nil), src.Reviews...)
	out.IssueComments = append([]RecordedComment(nil), src.IssueComments...)
	out.Rejected422 = append([]string(nil), src.Rejected422...)
	return out
}

func decodeMockJSON(r *http.Request, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("read request body: %w", err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("decode JSON body: %w", err)
	}
	return nil
}

func writeMockJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
