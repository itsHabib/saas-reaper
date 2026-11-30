package review

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeStore struct {
	mu         sync.Mutex
	digests    map[string]bool
	threads    []ThreadRecord
	savedRuns  []SaveRunInput
	superseded []SupersededRunInput
}

func (f *fakeStore) LoadPRState(_ context.Context, _, _ string, _ int) (PRState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	copied := make(map[string]bool, len(f.digests))
	for k, v := range f.digests {
		copied[k] = v
	}
	return PRState{PriorDigests: copied, OpenThreads: append([]ThreadRecord(nil), f.threads...)}, nil
}

func (f *fakeStore) SaveCompletedRun(_ context.Context, input SaveRunInput) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.savedRuns = append(f.savedRuns, input)
	for _, h := range input.ReviewedHunks {
		f.digests[h.Digest] = true
	}
	return int64(len(f.savedRuns)), nil
}

func (f *fakeStore) RecordSupersededRun(_ context.Context, input SupersededRunInput) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.superseded = append(f.superseded, input)
	return 99, nil
}

func (f *fakeStore) ResetSession(_ context.Context, _, _ string, _ int, _ string) error {
	return nil
}

type fakePasses struct {
	delay time.Duration
}

func (p *fakePasses) Run(ctx context.Context, _ []DiffFile) (Stage1Output, error) {
	if p.delay > 0 {
		select {
		case <-time.After(p.delay):
		case <-ctx.Done():
			return Stage1Output{}, ctx.Err()
		}
	}
	return Stage1Output{
		Mode:       "offline-deterministic",
		Passes:     []string{"logic-concurrency", "security-boundaries"},
		TokensUsed: 120,
		Findings:   []CandidateFinding{},
	}, nil
}

type fakeGitHub struct {
	mu      sync.Mutex
	reviews []string
}

func (g *fakeGitHub) FetchPullRequest(_ context.Context, _ string, pr int) (PullRequestMeta, error) {
	return PullRequestMeta{Number: pr, HeadSHA: "head"}, nil
}

func (g *fakeGitHub) FetchDiff(_ context.Context, _ string, _ int) (string, error) {
	return "", nil
}

func (g *fakeGitHub) SubmitReview(_ context.Context, _ string, _ int, headSHA string, _ GitHubReviewPayload) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.reviews = append(g.reviews, headSHA)
	return nil
}

func (g *fakeGitHub) PostIssueComment(_ context.Context, _ string, _ int, _ string) error {
	return nil
}

func TestCoordinatorSupersedesStaleInFlightRun(t *testing.T) {
	store := &fakeStore{digests: make(map[string]bool)}
	gh := &fakeGitHub{}
	coord, err := NewCoordinator(store, &fakePasses{delay: 150 * time.Millisecond}, gh, nil)
	if err != nil {
		t.Fatalf("NewCoordinator failed: %v", err)
	}

	diffText := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,1 +1,2 @@\n package a\n+var x = 1\n"
	errCh := make(chan error, 1)
	go func() {
		_, runErr := coord.Review(context.Background(), Request{
			Repo:     "acme/checkout",
			PRNumber: 42,
			HeadSHA:  "sha-1",
			Diff:     diffText,
			Publish:  true,
		})
		errCh <- runErr
	}()

	time.Sleep(30 * time.Millisecond)
	report2, err2 := coord.Review(context.Background(), Request{
		Repo:     "acme/checkout",
		PRNumber: 42,
		HeadSHA:  "sha-2",
		Diff:     diffText,
		Publish:  true,
	})
	if err2 != nil {
		t.Fatalf("second review failed: %v", err2)
	}
	if report2.HeadSHA != "sha-2" || report2.Status != "completed" {
		t.Fatalf("unexpected second report: %+v", report2)
	}

	err1 := <-errCh
	if !errors.Is(err1, ErrSuperseded) {
		t.Fatalf("expected first run to return ErrSuperseded, got %v", err1)
	}
	if len(gh.reviews) != 1 || gh.reviews[0] != "sha-2" {
		t.Fatalf("expected only sha-2 published to GitHub, got %+v", gh.reviews)
	}
	if len(store.superseded) != 1 || store.superseded[0].HeadSHA != "sha-1" || store.superseded[0].SupersededBy != "sha-2" {
		t.Fatalf("expected sha-1 superseded audit, got %+v", store.superseded)
	}
}
