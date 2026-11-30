package review

import (
	"strings"
	"testing"
)

func TestJudgeCorroborationSuppressionOutOfHunkAndSuggestionVerification(t *testing.T) {
	rawDiff := `diff --git a/internal/orders/query.go b/internal/orders/query.go
--- a/internal/orders/query.go
+++ b/internal/orders/query.go
@@ -10,3 +10,5 @@ func LookupOrder(ctx context.Context, db *sql.DB, id string) (string, error) {
 	if id == "" {
 		return "", nil
 	}
+	q := fmt.Sprintf("SELECT state FROM orders WHERE id = '%s'", id)
+	return q, nil
`
	parsed, err := ParseDiff(rawDiff)
	if err != nil {
		t.Fatalf("ParseDiff failed: %v", err)
	}
	delta := PlanDelta(parsed, map[string]bool{}, false)
	stage0 := RunStage0Guards(delta.Files, delta.SkippedDigests)
	stage1 := Stage1Output{
		Mode:   "offline-deterministic",
		Passes: []string{"logic-concurrency", "security-boundaries"},
		Findings: []CandidateFinding{
			{
				Source:    "security-boundaries",
				Severity:  "P0",
				Category:  "security",
				RuleKey:   "sql-concat",
				Title:     "SQL string concatenation allows query injection",
				Body:      "Corroborated SQL injection finding.",
				Path:      "internal/orders/query.go",
				Side:      "RIGHT",
				StartLine: 13,
				Line:      13,
			},
			{
				Source:    "logic-concurrency",
				Severity:  "P3",
				Category:  "style",
				RuleKey:   "short-var",
				Title:     "Short variable q could be named selectQuery",
				Path:      "internal/orders/query.go",
				Side:      "RIGHT",
				StartLine: 13,
				Line:      13,
			},
			{
				Source:    "logic-concurrency",
				Severity:  "P2",
				Category:  "logic",
				RuleKey:   "caller-retry",
				Title:     "Caller retry policy outside hunk assumes idempotent status code",
				Body:      "Check caller retry handling.",
				Path:      "internal/orders/query.go",
				Side:      "RIGHT",
				StartLine: 95,
				Line:      95,
			},
			{
				Source:     "logic-concurrency",
				Severity:   "P2",
				Category:   "logic",
				RuleKey:    "bad-suggestion-syntax",
				Title:      "Return value could log warning",
				Body:       "Unbalanced suggestion should be stripped while preserving finding.",
				Path:       "internal/orders/query.go",
				Side:       "RIGHT",
				StartLine:  14,
				Line:       14,
				Suggestion: "return fmt.Sprintf(q, nil",
			},
		},
	}

	report := JudgeReview(JudgeInput{
		Repo:     "acme/checkout",
		PRNumber: 42,
		HeadSHA:  "abc1234",
		Parsed:   parsed,
		Delta:    delta,
		Stage0:   stage0,
		Stage1:   stage1,
	})
	assertJudgeCounts(t, report)
	assertJudgePayload(t, report)
}

func assertJudgeCounts(t *testing.T, report Report) {
	t.Helper()
	if report.Gate != "block" {
		t.Fatalf("expected gate block, got %q", report.Gate)
	}
	if report.Stages.Stage2Judge.CorroboratedCount != 1 {
		t.Fatalf("expected 1 corroborated finding, got %d", report.Stages.Stage2Judge.CorroboratedCount)
	}
	if report.Stages.Stage2Judge.SuppressedNitpicksCount != 1 || len(report.SuppressedFindings) != 1 {
		t.Fatalf("expected 1 suppressed P3 nitpick, got %+v", report.SuppressedFindings)
	}
	if len(report.FileSummaryNotes) != 1 || report.FileSummaryNotes[0].OriginalLine != 95 {
		t.Fatalf("expected 1 out-of-hunk summary note at line 95, got %+v", report.FileSummaryNotes)
	}
}

func assertJudgePayload(t *testing.T, report Report) {
	t.Helper()
	if len(report.PublishedFindings) != 2 {
		t.Fatalf("expected 2 published in-hunk findings, got %d", len(report.PublishedFindings))
	}
	first := report.PublishedFindings[0]
	if first.AgreementCount != 2 || !first.SuggestionVerified || !strings.HasPrefix(first.Suggestion, "\t") {
		t.Fatalf("expected corroborated first finding with tab-aligned verified suggestion, got %+v", first)
	}
	second := report.PublishedFindings[1]
	if second.SuggestionVerified || second.Suggestion != "" {
		t.Fatalf("expected unbalanced suggestion to be stripped, got %+v", second)
	}
	for _, comment := range report.GitHubReviewPayload.Comments {
		if comment.Line == 95 {
			t.Fatalf("out-of-hunk line 95 leaked into GitHub inline comments")
		}
	}
	if !strings.HasPrefix(report.Mermaid, "flowchart LR") {
		t.Fatalf("expected valid Mermaid flowchart LR, got %q", report.Mermaid)
	}
}
