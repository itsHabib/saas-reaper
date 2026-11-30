package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/githubwire"
	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/passes"
	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/store/sqlite"
)

func signPayload(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestAuthoritySeparationAndWebhookFlow(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatalf("sqlite.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	mockGH := githubwire.NewMockServer()
	ghServer := httptest.NewServer(mockGH)
	defer ghServer.Close()

	diffText := `diff --git a/orders/q.go b/orders/q.go
--- a/orders/q.go
+++ b/orders/q.go
@@ -10,2 +10,3 @@ func Lookup(db *sql.DB, id string) {
 	_ = id
+	q := fmt.Sprintf("SELECT * FROM orders WHERE id = '%s'", id)
 	_ = q
`
	seedBytes, _ := json.Marshal(githubwire.SeedPullRequestInput{
		Repo:     "acme/checkout",
		PRNumber: 42,
		Title:    "SQL lookup",
		BaseSHA:  "base-1",
		HeadSHA:  "head-1",
		Diff:     diffText,
	})
	seedReq, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, ghServer.URL+"/_mock/pulls", bytes.NewReader(seedBytes))
	seedReq.Header.Set("Content-Type", "application/json")
	seedResp, err := http.DefaultClient.Do(seedReq)
	if err != nil || seedResp.StatusCode != http.StatusOK {
		t.Fatalf("seed mock PR failed: err=%v", err)
	}
	_ = seedResp.Body.Close()

	coord, err := review.NewCoordinator(store, passes.NewRunner(passes.Config{}), githubwire.NewClient(ghServer.URL, "gh-tok"), nil)
	if err != nil {
		t.Fatalf("NewCoordinator failed: %v", err)
	}
	srv, err := New(coord, store, Config{
		WebhookSecret: "wh-sec-1",
		AdminToken:    "adm-tok-2",
		ReadToken:     "rd-tok-3",
		AdminActor:    "ops",
	}, nil)
	if err != nil {
		t.Fatalf("api.New failed: %v", err)
	}
	defer func() { _ = srv.Shutdown(context.Background()) }()

	mux := http.NewServeMux()
	srv.Register(mux)

	// Reject collapsed credentials.
	if _, err := New(coord, store, Config{WebhookSecret: "same", AdminToken: "same", ReadToken: "rd"}, nil); err == nil {
		t.Fatalf("expected collapsed credentials to fail")
	}

	// Studio must be 404 when not registered.
	studioRec := httptest.NewRecorder()
	mux.ServeHTTP(studioRec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/studio/api/presets", nil))
	if studioRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when Studio unregistered, got %d", studioRec.Code)
	}

	// Cross-token rejection in all directions.
	triggerReq := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/reviews/trigger", bytes.NewReader([]byte(`{}`)))
	triggerReq.Header.Set("Authorization", "Bearer rd-tok-3")
	triggerRec := httptest.NewRecorder()
	mux.ServeHTTP(triggerRec, triggerReq)
	if triggerRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected read token rejected on admin trigger, got %d", triggerRec.Code)
	}

	auditReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/audit", nil)
	auditReq.Header.Set("Authorization", "Bearer adm-tok-2")
	auditRec := httptest.NewRecorder()
	mux.ServeHTTP(auditRec, auditReq)
	if auditRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected admin token rejected on read audit, got %d", auditRec.Code)
	}

	// Webhook rejects bearer token without valid HMAC.
	badHook := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/webhooks/github", bytes.NewReader([]byte(`{}`)))
	badHook.Header.Set("Authorization", "Bearer adm-tok-2")
	badHook.Header.Set("X-GitHub-Event", "ping")
	badHookRec := httptest.NewRecorder()
	mux.ServeHTTP(badHookRec, badHook)
	if badHookRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected bearer token rejected on webhook, got %d", badHookRec.Code)
	}

	// Valid signed pull_request webhook with X-Reaper-Wait: 1 succeeds.
	prEvt := []byte(`{"action":"opened","pull_request":{"number":42,"base":{"sha":"base-1"},"head":{"sha":"head-1"}},"repository":{"full_name":"acme/checkout"}}`)
	hookReq := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/webhooks/github", bytes.NewReader(prEvt))
	hookReq.Header.Set("X-GitHub-Event", "pull_request")
	hookReq.Header.Set("X-Hub-Signature-256", signPayload("wh-sec-1", prEvt))
	hookReq.Header.Set("X-Reaper-Wait", "1")
	hookRec := httptest.NewRecorder()
	mux.ServeHTTP(hookRec, hookReq)
	if hookRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for synchronous signed webhook, got %d %s", hookRec.Code, hookRec.Body.String())
	}

	// Read plane lists review, thread, and audit with read token.
	readAuditReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/audit?limit=10", nil)
	readAuditReq.Header.Set("Authorization", "Bearer rd-tok-3")
	readAuditRec := httptest.NewRecorder()
	mux.ServeHTTP(readAuditRec, readAuditReq)
	if readAuditRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /v1/audit, got %d", readAuditRec.Code)
	}
}
