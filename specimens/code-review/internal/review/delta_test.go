package review

import "testing"

func TestPlanDeltaAndResolveFixedThreads(t *testing.T) {
	commit2Diff := `diff --git a/internal/orders/query.go b/internal/orders/query.go
--- a/internal/orders/query.go
+++ b/internal/orders/query.go
@@ -10,4 +10,4 @@ func LookupOrder(ctx context.Context, db *sql.DB, id string) (string, error) {
-	q := fmt.Sprintf("SELECT state FROM orders WHERE id = '%s'", id)
+	row := db.QueryRowContext(ctx, "SELECT state FROM orders WHERE id = ?", id)
 	return "", nil
 }
diff --git a/internal/payments/webhook.go b/internal/payments/webhook.go
--- a/internal/payments/webhook.go
+++ b/internal/payments/webhook.go
@@ -5,3 +5,4 @@ func HandleCharge() {
 	// unchanged context
+	logCharge()
 }
`
	parsed, err := ParseDiff(commit2Diff)
	if err != nil {
		t.Fatalf("ParseDiff failed: %v", err)
	}
	unchangedDigest := parsed.Files[1].Hunks[0].Digest
	plan := PlanDelta(parsed, map[string]bool{unchangedDigest: true}, false)
	if plan.TotalHunks != 2 || plan.SkippedUnchangedHunks != 1 || plan.ReviewedHunks != 1 {
		t.Fatalf("unexpected delta counts: %+v", plan)
	}
	if plan.TokensSavedByDelta <= 0 {
		t.Fatalf("expected positive tokens saved by delta, got %d", plan.TokensSavedByDelta)
	}

	openThreads := []ThreadRecord{
		{
			ThreadID: "thr-1",
			Path:     "internal/orders/query.go",
			Line:     11,
			RuleKey:  "sql-concat",
			Title:    "SQL string concatenation allows query injection",
			Status:   "open",
		},
		{
			ThreadID: "thr-2",
			Path:     "internal/payments/webhook.go",
			Line:     6,
			RuleKey:  "unbounded-body-read",
			Title:    "Unbounded request body read risks memory exhaustion",
			Status:   "open",
		},
	}
	resolved, remaining := ResolveFixedThreads(plan, openThreads, nil, nil, "sha-commit-2")
	if len(resolved) != 1 || resolved[0].ThreadID != "thr-1" || resolved[0].ResolvedBySHA != "sha-commit-2" {
		t.Fatalf("expected thr-1 to resolve, got %+v", resolved)
	}
	if remaining != 1 {
		t.Fatalf("expected 1 remaining open thread (on untouched hunk), got %d", remaining)
	}
}
