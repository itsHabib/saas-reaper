package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
)

func TestStoreDurabilityThreadsAndAtomicAudit(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "review.db")
	ctx := context.Background()
	seedDurabilityFixture(ctx, t, dbPath)

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })

	state, err := reopened.LoadPRState(ctx, "pr", "acme/checkout", 42)
	if err != nil {
		t.Fatalf("LoadPRState failed: %v", err)
	}
	if !state.PriorDigests["sha256:hunk1"] || len(state.OpenThreads) != 1 {
		t.Fatalf("expected persisted hunk digest and 1 open thread, got %+v", state)
	}

	resolveThreadInDB(ctx, t, reopened, state.OpenThreads[0].ThreadID)
	assertPostResolveState(ctx, t, reopened)
}

func seedDurabilityFixture(ctx context.Context, t *testing.T, dbPath string) {
	t.Helper()
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	report1 := review.Report{
		Repo:     "acme/checkout",
		PRNumber: 42,
		HeadSHA:  "sha-1",
		Status:   "completed",
		Gate:     "block",
		PublishedFindings: []review.PublishedFinding{
			{
				ID:       "F-1",
				Severity: "P0",
				Category: "security",
				RuleKey:  "sql-concat",
				Title:    "SQL concat",
				Path:     "query.go",
				Side:     "RIGHT",
				Line:     12,
			},
		},
	}
	runID1, err := store.SaveCompletedRun(ctx, review.SaveRunInput{
		ScopeKey:      "pr",
		Actor:         "webhook:github",
		BaseSHA:       "base-0",
		Report:        report1,
		ReviewedHunks: []review.ReviewedHunkInput{{Path: "query.go", Digest: "sha256:hunk1"}},
	})
	if err != nil || runID1 != 1 {
		t.Fatalf("SaveCompletedRun 1 failed: id=%d err=%v", runID1, err)
	}
	if _, err := store.RecordSupersededRun(ctx, review.SupersededRunInput{
		ScopeKey:     "pr",
		Actor:        "webhook:github",
		Repo:         "acme/checkout",
		PRNumber:     42,
		HeadSHA:      "sha-old",
		SupersededBy: "sha-2",
	}); err != nil {
		t.Fatalf("RecordSupersededRun failed: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}

func resolveThreadInDB(ctx context.Context, t *testing.T, store *Store, threadID string) {
	t.Helper()
	_, err := store.SaveCompletedRun(ctx, review.SaveRunInput{
		ScopeKey: "pr",
		Actor:    "webhook:github",
		BaseSHA:  "base-0",
		Report: review.Report{
			Repo:     "acme/checkout",
			PRNumber: 42,
			HeadSHA:  "sha-2",
			Status:   "completed",
			Gate:     "pass",
		},
		ReviewedHunks: []review.ReviewedHunkInput{{Path: "query.go", Digest: "sha256:hunk2"}},
		ResolvedThreads: []review.ResolvedThread{
			{
				ThreadID:      threadID,
				Path:          "query.go",
				Line:          12,
				Title:         "SQL concat",
				ResolvedBySHA: "sha-2",
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveCompletedRun 2 failed: %v", err)
	}
}

func assertPostResolveState(ctx context.Context, t *testing.T, store *Store) {
	t.Helper()
	openAfter, err := store.ListThreads(ctx, "pr", "acme/checkout", 42, "open")
	if err != nil || len(openAfter) != 0 {
		t.Fatalf("expected 0 open threads after resolution, got %+v (err=%v)", openAfter, err)
	}
	audit, err := store.ListAudit(ctx, 20)
	if err != nil || len(audit) != 4 {
		t.Fatalf("expected 4 audit rows newest-first, got %+v (err=%v)", audit, err)
	}
	if audit[0].Sequence <= audit[len(audit)-1].Sequence {
		t.Fatalf("expected audit ordered sequence DESC, got %+v", audit)
	}
}

func TestStoreRejectsEmptyPathAndRollsBackCancelledTx(t *testing.T) {
	if _, err := Open("   "); err == nil {
		t.Fatalf("expected Open with empty path to fail")
	}
	store, err := Open(filepath.Join(t.TempDir(), "rollback.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.SaveCompletedRun(cancelled, review.SaveRunInput{
		ScopeKey: "pr",
		Actor:    "operator",
		Report:   review.Report{Repo: "acme/x", PRNumber: 1, HeadSHA: "h1", Status: "completed", Gate: "pass"},
	}); err == nil {
		t.Fatalf("expected cancelled context save to fail")
	}
	audit, err := store.ListAudit(context.Background(), 10)
	if err != nil || len(audit) != 0 {
		t.Fatalf("expected 0 audit rows after cancelled tx, got %+v (err=%v)", audit, err)
	}
}
