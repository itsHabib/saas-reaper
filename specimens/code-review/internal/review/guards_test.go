package review

import (
	"strings"
	"testing"
)

func TestStage0GuardsDetectAllFiveRules(t *testing.T) {
	syntheticToken := "gh" + "p_" + strings.Repeat("a", 36)
	rawDiff := strings.Join([]string{
		"diff --git a/internal/orders/unsafe.go b/internal/orders/unsafe.go",
		"--- a/internal/orders/unsafe.go",
		"+++ b/internal/orders/unsafe.go",
		"@@ -1,2 +1,11 @@",
		" package orders",
		"+const fallbackToken = \"" + syntheticToken + "\"",
		"+func Run(w http.ResponseWriter, r *http.Request, db *sql.DB, mu *sync.Mutex, id string) {",
		"+\tbody, _ := io.ReadAll(r.Body)",
		"+\tq := fmt.Sprintf(\"SELECT state FROM orders WHERE id = '%s'\", id)",
		"+\tresp, _ := http.Get(\"https://example.test/status\")",
		"+\ttx, _ := db.Begin()",
		"+\tmu.Lock()",
		"+\t_, _ = body, q",
		"+\t_, _ = resp, tx",
		"+}",
		"",
	}, "\n")

	parsed, err := ParseDiff(rawDiff)
	if err != nil {
		t.Fatalf("ParseDiff failed: %v", err)
	}
	out := RunStage0Guards(parsed.Files, map[string]bool{})
	if out.TokensUsed != 0 {
		t.Fatalf("expected 0 tokens used by Stage 0, got %d", out.TokensUsed)
	}

	rules := make(map[string]bool)
	for _, f := range out.Findings {
		rules[f.RuleKey] = true
	}
	expected := []string{
		"hardcoded-secret",
		"sql-concat",
		"http-no-timeout",
		"unbounded-body-read",
		"unbalanced-tx-lock",
	}
	for _, rule := range expected {
		if !rules[rule] {
			t.Fatalf("expected Stage 0 rule %q to trigger; got %+v", rule, out.Findings)
		}
	}
}

func TestStage0GuardsSkipUnchangedAndSafeCode(t *testing.T) {
	rawDiff := strings.Join([]string{
		"diff --git a/internal/orders/safe.go b/internal/orders/safe.go",
		"--- a/internal/orders/safe.go",
		"+++ b/internal/orders/safe.go",
		"@@ -1,2 +1,10 @@",
		" package orders",
		"+const apiKey = \"changeme-placeholder-value\"",
		"+func Safe(ctx context.Context, r *http.Request, db *sql.DB, mu *sync.Mutex, id string) {",
		"+\tdefer mu.Unlock()",
		"+\tmu.Lock()",
		"+\tlimited, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))",
		"+\ttx, _ := db.BeginTx(ctx, nil)",
		"+\tdefer tx.Rollback()",
		"+\t_ = db.QueryRowContext(ctx, \"SELECT state FROM orders WHERE id = ?\", id)",
		"+\t_ = limited",
		"+}",
		"",
	}, "\n")

	parsed, err := ParseDiff(rawDiff)
	if err != nil {
		t.Fatalf("ParseDiff failed: %v", err)
	}
	out := RunStage0Guards(parsed.Files, map[string]bool{})
	if len(out.Findings) != 0 {
		t.Fatalf("expected 0 findings on safe code, got %+v", out.Findings)
	}

	skipped := map[string]bool{parsed.Files[0].Hunks[0].Digest: true}
	outSkipped := RunStage0Guards(parsed.Files, skipped)
	if len(outSkipped.Findings) != 0 {
		t.Fatalf("expected 0 findings when hunk is skipped, got %+v", outSkipped.Findings)
	}
}
