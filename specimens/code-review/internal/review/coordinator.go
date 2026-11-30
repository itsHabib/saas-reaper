package review

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// PassRunner executes Stage 1 specialist passes against non-skipped diff hunks.
type PassRunner interface {
	Run(ctx context.Context, files []DiffFile) (Stage1Output, error)
}

// GitHubClient fetches pull request diffs and publishes consolidated reviews.
type GitHubClient interface {
	FetchPullRequest(ctx context.Context, repo string, prNumber int) (PullRequestMeta, error)
	FetchDiff(ctx context.Context, repo string, prNumber int) (string, error)
	SubmitReview(ctx context.Context, repo string, prNumber int, headSHA string, payload GitHubReviewPayload) error
	PostIssueComment(ctx context.Context, repo string, prNumber int, body string) error
}

// SaveRunInput bundles all state persisted atomically for a completed review run.
type SaveRunInput struct {
	ScopeKey        string
	Actor           string
	BaseSHA         string
	Report          Report
	ReviewedHunks   []ReviewedHunkInput
	ResolvedThreads []ResolvedThread
}

// ReviewedHunkInput records one reviewed hunk digest to persist for future incremental delta skips.
type ReviewedHunkInput struct {
	Path   string
	Digest string
}

// SupersededRunInput records a cancelled run superseded by a newer head commit.
type SupersededRunInput struct {
	ScopeKey     string
	Actor        string
	Repo         string
	PRNumber     int
	BaseSHA      string
	HeadSHA      string
	SupersededBy string
}

// Store is the durable persistence authority for review runs, hunk digests, threads, and audit events.
type Store interface {
	LoadPRState(ctx context.Context, scopeKey, repo string, prNumber int) (PRState, error)
	SaveCompletedRun(ctx context.Context, input SaveRunInput) (int64, error)
	RecordSupersededRun(ctx context.Context, input SupersededRunInput) (int64, error)
	ResetSession(ctx context.Context, scopeKey, repo string, prNumber int, actor string) error
}

type prKey struct {
	scopeKey string
	repo     string
	prNumber int
}

type activeRun struct {
	seq          uint64
	headSHA      string
	cancel       context.CancelFunc
	mu           sync.Mutex
	supersededBy string
}

func (a *activeRun) markSuperseded(newSHA string) {
	a.mu.Lock()
	a.supersededBy = newSHA
	a.mu.Unlock()
	a.cancel()
}

func (a *activeRun) supersededTarget() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.supersededBy
}

// Coordinator sequences per-PR reviews, supersedes stale in-flight heads, runs Stages 0-2,
// commits atomic state, and publishes verified reviews to GitHub.
type Coordinator struct {
	store  Store
	passes PassRunner
	github GitHubClient
	logger *slog.Logger
	mu     sync.Mutex
	seq    uint64
	active map[prKey]*activeRun
}

// NewCoordinator wires the pure review pipeline to its storage, specialist passes, and GitHub client.
func NewCoordinator(store Store, passes PassRunner, github GitHubClient, logger *slog.Logger) (*Coordinator, error) {
	if store == nil || passes == nil {
		return nil, fmt.Errorf("%w: store and pass runner are required", ErrInvalidInput)
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Coordinator{
		store:  store,
		passes: passes,
		github: github,
		logger: logger,
		active: make(map[prKey]*activeRun),
	}, nil
}

// Review executes Stages 0-2 for one pull request commit, cancelling any older active run on the same PR.
func (c *Coordinator) Review(ctx context.Context, req Request) (Report, error) {
	normalized, err := normalizeRequest(req)
	if err != nil {
		return Report{}, err
	}
	key := prKey{scopeKey: normalized.ScopeKey, repo: normalized.Repo, prNumber: normalized.PRNumber}
	runCtx, entry := c.registerActiveRun(ctx, key, normalized.HeadSHA)
	defer entry.cancel()
	defer c.clearActiveRun(key, entry.seq)

	if normalized.ResetBefore {
		if err := c.store.ResetSession(runCtx, normalized.ScopeKey, normalized.Repo, normalized.PRNumber, normalized.Actor); err != nil {
			return Report{}, fmt.Errorf("reset studio session: %w", err)
		}
	}

	diffText, err := c.resolveDiff(runCtx, normalized)
	if err != nil {
		return c.handleCancellationOrError(key, entry, normalized, err)
	}
	parsed, err := ParseDiff(diffText)
	if err != nil {
		return Report{}, err
	}
	state, err := c.store.LoadPRState(runCtx, normalized.ScopeKey, normalized.Repo, normalized.PRNumber)
	if err != nil {
		return c.handleCancellationOrError(key, entry, normalized, fmt.Errorf("load pr state: %w", err))
	}

	delta := PlanDelta(parsed, state.PriorDigests, normalized.ForceFull)
	stage0 := RunStage0Guards(delta.Files, delta.SkippedDigests)
	stage1, err := c.passes.Run(runCtx, delta.Files)
	if err != nil {
		return c.handleCancellationOrError(key, entry, normalized, fmt.Errorf("stage 1 passes: %w", err))
	}
	if entry.supersededTarget() != "" || runCtx.Err() != nil {
		return c.recordSuperseded(entry, normalized)
	}

	report := JudgeReview(JudgeInput{
		Repo:        normalized.Repo,
		PRNumber:    normalized.PRNumber,
		HeadSHA:     normalized.HeadSHA,
		Parsed:      parsed,
		Delta:       delta,
		Stage0:      stage0,
		Stage1:      stage1,
		MinSeverity: normalized.MinSeverity,
		OpenThreads: state.OpenThreads,
	})
	return c.persistAndPublish(ctx, key, entry, normalized, delta, report)
}

// FetchAndReview loads PR metadata and diff from GitHub before running Review.
func (c *Coordinator) FetchAndReview(ctx context.Context, req Request) (Report, error) {
	if c.github == nil {
		return Report{}, ErrMissingGitHub
	}
	meta, err := c.github.FetchPullRequest(ctx, req.Repo, req.PRNumber)
	if err != nil {
		return Report{}, fmt.Errorf("fetch pull request metadata: %w", err)
	}
	if req.HeadSHA == "" {
		req.HeadSHA = meta.HeadSHA
	}
	if req.BaseSHA == "" {
		req.BaseSHA = meta.BaseSHA
	}
	return c.Review(ctx, req)
}

func normalizeRequest(req Request) (Request, error) {
	req.Repo = strings.TrimSpace(req.Repo)
	req.HeadSHA = strings.TrimSpace(req.HeadSHA)
	req.BaseSHA = strings.TrimSpace(req.BaseSHA)
	if req.Repo == "" || req.PRNumber <= 0 || req.HeadSHA == "" {
		return Request{}, fmt.Errorf("%w: repo, prNumber, and headSha are required", ErrInvalidInput)
	}
	if strings.TrimSpace(req.ScopeKey) == "" {
		req.ScopeKey = "pr"
	}
	if strings.TrimSpace(req.Actor) == "" {
		req.Actor = "operator"
	}
	minSev := normalizeSeverity(req.MinSeverity)
	if minSev == "" {
		minSev = "P2"
	}
	req.MinSeverity = minSev
	return req, nil
}

func (c *Coordinator) registerActiveRun(ctx context.Context, key prKey, headSHA string) (context.Context, *activeRun) {
	runCtx, cancel := context.WithCancel(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	if prior, exists := c.active[key]; exists {
		prior.markSuperseded(headSHA)
	}
	entry := &activeRun{
		seq:     c.seq,
		headSHA: headSHA,
		cancel:  cancel,
	}
	c.active[key] = entry
	return runCtx, entry
}

func (c *Coordinator) clearActiveRun(key prKey, seq uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if current, exists := c.active[key]; exists && current.seq == seq {
		delete(c.active, key)
	}
}

func (c *Coordinator) isCurrent(key prKey, seq uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	current, exists := c.active[key]
	return exists && current.seq == seq
}

func (c *Coordinator) resolveDiff(ctx context.Context, req Request) (string, error) {
	if strings.TrimSpace(req.Diff) != "" {
		return req.Diff, nil
	}
	if c.github == nil {
		return "", ErrMissingGitHub
	}
	diffText, err := c.github.FetchDiff(ctx, req.Repo, req.PRNumber)
	if err != nil {
		return "", fmt.Errorf("fetch pr diff: %w", err)
	}
	return diffText, nil
}

func (c *Coordinator) handleCancellationOrError(key prKey, entry *activeRun, req Request, err error) (Report, error) {
	if entry.supersededTarget() != "" || !c.isCurrent(key, entry.seq) {
		return c.recordSuperseded(entry, req)
	}
	return Report{}, err
}

func (c *Coordinator) recordSuperseded(entry *activeRun, req Request) (Report, error) {
	target := entry.supersededTarget()
	auditCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	runID, storeErr := c.store.RecordSupersededRun(auditCtx, SupersededRunInput{
		ScopeKey:     req.ScopeKey,
		Actor:        req.Actor,
		Repo:         req.Repo,
		PRNumber:     req.PRNumber,
		BaseSHA:      req.BaseSHA,
		HeadSHA:      req.HeadSHA,
		SupersededBy: target,
	})
	if storeErr != nil {
		c.logger.Error("record superseded review run", "repo", req.Repo, "pr", req.PRNumber, "headSha", req.HeadSHA, "error", storeErr)
	}
	return Report{
		RunID:    runID,
		Repo:     req.Repo,
		PRNumber: req.PRNumber,
		HeadSHA:  req.HeadSHA,
		Status:   "superseded",
	}, ErrSuperseded
}

func (c *Coordinator) persistAndPublish(
	ctx context.Context,
	key prKey,
	entry *activeRun,
	req Request,
	delta DeltaPlan,
	report Report,
) (Report, error) {
	if entry.supersededTarget() != "" || !c.isCurrent(key, entry.seq) {
		return c.recordSuperseded(entry, req)
	}
	hunks := collectReviewedHunks(delta.Files)
	runID, err := c.store.SaveCompletedRun(ctx, SaveRunInput{
		ScopeKey:        req.ScopeKey,
		Actor:           req.Actor,
		BaseSHA:         req.BaseSHA,
		Report:          report,
		ReviewedHunks:   hunks,
		ResolvedThreads: report.Delta.ResolvedThreads,
	})
	if err != nil {
		return Report{}, fmt.Errorf("persist completed review: %w", err)
	}
	report.RunID = runID

	if !req.Publish || c.github == nil {
		return report, nil
	}
	if entry.supersededTarget() != "" || !c.isCurrent(key, entry.seq) {
		return c.recordSuperseded(entry, req)
	}
	if err := c.github.SubmitReview(ctx, req.Repo, req.PRNumber, req.HeadSHA, report.GitHubReviewPayload); err != nil {
		return report, fmt.Errorf("publish github review: %w", err)
	}
	if len(report.Delta.ResolvedThreads) > 0 {
		comment := formatResolutionComment(req.HeadSHA, report.Delta.ResolvedThreads)
		if err := c.github.PostIssueComment(ctx, req.Repo, req.PRNumber, comment); err != nil {
			c.logger.Warn("post resolved-threads summary comment", "repo", req.Repo, "pr", req.PRNumber, "error", err)
		}
	}
	return report, nil
}

func collectReviewedHunks(files []DiffFile) []ReviewedHunkInput {
	out := []ReviewedHunkInput{}
	for _, file := range files {
		for _, hunk := range file.Hunks {
			if hunk.SkippedUnchanged {
				continue
			}
			out = append(out, ReviewedHunkInput{
				Path:   file.Path,
				Digest: hunk.Digest,
			})
		}
	}
	return out
}

func formatResolutionComment(headSHA string, resolved []ResolvedThread) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "Reaper auto-resolved %d review thread(s) in `%s`:\n", len(resolved), headSHA)
	for _, thr := range resolved {
		fmt.Fprintf(&builder, "- `%s` (`%s:%d`): %s\n", thr.ThreadID, thr.Path, thr.Line, thr.Title)
	}
	return builder.String()
}
