package passes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
)

func TestOfflineParallelPassesCatchMultiLangDefectsAndNitpicks(t *testing.T) {
	rawDiff := `diff --git a/billing.ts b/billing.ts
--- a/billing.ts
+++ b/billing.ts
@@ -10,4 +10,5 @@ export async function handleBilling(req: Request) {
   const record = await prisma.invoice.findUnique({ where: { id: req.id } })
+  chargeCustomer(record.customerId)
+  if (req.mode == "auto") { return record }
   return record
 }
diff --git a/worker.py b/worker.py
--- a/worker.py
+++ b/worker.py
@@ -1,2 +1,4 @@
+def queue_jobs(items=[]):
+    print("queued")
+    return items
`
	parsed, err := review.ParseDiff(rawDiff)
	if err != nil {
		t.Fatalf("ParseDiff failed: %v", err)
	}
	runner := NewRunner(Config{})
	out, err := runner.Run(context.Background(), parsed.Files)
	if err != nil {
		t.Fatalf("Runner.Run failed: %v", err)
	}
	if out.Mode != "offline-deterministic" || out.TokensUsed <= 0 {
		t.Fatalf("unexpected Stage1 metadata: %+v", out)
	}
	rules := make(map[string]bool)
	for _, f := range out.Findings {
		rules[f.RuleKey] = true
	}
	for _, want := range []string{"floating-promise", "loose-equality", "mutable-default-arg", "debug-or-todo-nit"} {
		if !rules[want] {
			t.Fatalf("expected rule %q in Stage 1 output, got %+v", want, out.Findings)
		}
	}
}

func TestRunnerRespectsCancellationDuringDelay(t *testing.T) {
	parsed, err := review.ParseDiff("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,1 +1,2 @@\n package a\n+var x = 1\n")
	if err != nil {
		t.Fatalf("ParseDiff failed: %v", err)
	}
	runner := NewRunner(Config{PassDelay: 300 * time.Millisecond})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, runErr := runner.Run(ctx, parsed.Files)
	if !errors.Is(runErr, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", runErr)
	}
}

func TestBYOModelPassParsing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		resp := chatCompletionResponse{
			Choices: []chatChoice{
				{
					Message: chatMessage{
						Role:    "assistant",
						Content: `{"findings":[{"severity":"P1","category":"logic","ruleKey":"byo-test","title":"BYO finding","body":"Body","path":"a.go","side":"RIGHT","startLine":2,"line":2}]}`,
					},
				},
			},
			Usage: chatUsage{TotalTokens: 111},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	parsed, err := review.ParseDiff("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,1 +1,2 @@\n package a\n+var x = 1\n")
	if err != nil {
		t.Fatalf("ParseDiff failed: %v", err)
	}
	runner := NewRunner(Config{BaseURL: srv.URL, Model: "test-model"})
	out, err := runner.Run(context.Background(), parsed.Files)
	if err != nil {
		t.Fatalf("BYO Runner.Run failed: %v", err)
	}
	if out.Mode != "byo-llm" || out.TokensUsed != 222 || len(out.Findings) != 2 {
		t.Fatalf("unexpected BYO output: %+v", out)
	}
}
