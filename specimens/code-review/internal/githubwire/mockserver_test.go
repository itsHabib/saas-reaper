package githubwire

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
)

func TestMockServerStrict422AndClientRoundTrip(t *testing.T) {
	mock := NewMockServer()
	ts := httptest.NewServer(mock)
	defer ts.Close()

	diffText := `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -10,2 +10,3 @@ func Run() {
 	x := 1
+	y := 2
 	_ = x + y
`
	seedBody, _ := json.Marshal(SeedPullRequestInput{
		Repo:     "acme/checkout",
		PRNumber: 42,
		Title:    "Fix order query",
		BaseSHA:  "base-1",
		HeadSHA:  "head-1",
		Diff:     diffText,
	})
	seedReq, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, ts.URL+"/_mock/pulls", bytes.NewReader(seedBody))
	seedReq.Header.Set("Content-Type", "application/json")
	seedResp, err := http.DefaultClient.Do(seedReq)
	if err != nil || seedResp.StatusCode != http.StatusOK {
		t.Fatalf("seed PR failed: err=%v resp=%v", err, seedResp)
	}
	_ = seedResp.Body.Close()

	client := NewClient(ts.URL, "test-gh-token")
	meta, err := client.FetchPullRequest(context.Background(), "acme/checkout", 42)
	if err != nil || meta.HeadSHA != "head-1" {
		t.Fatalf("FetchPullRequest failed: err=%v meta=%+v", err, meta)
	}
	gotDiff, err := client.FetchDiff(context.Background(), "acme/checkout", 42)
	if err != nil || !strings.Contains(gotDiff, "+	y := 2") {
		t.Fatalf("FetchDiff failed: err=%v diff=%q", err, gotDiff)
	}

	// Valid in-hunk comment succeeds.
	err = client.SubmitReview(context.Background(), "acme/checkout", 42, "head-1", review.GitHubReviewPayload{
		Event: "COMMENT",
		Body:  "Review",
		Comments: []review.GitHubReviewComment{
			{Path: "a.go", Side: "RIGHT", Line: 11, Body: "Check y"},
		},
	})
	if err != nil {
		t.Fatalf("expected valid review to succeed, got %v", err)
	}

	// Out-of-hunk comment fails with 422.
	err = client.SubmitReview(context.Background(), "acme/checkout", 42, "head-1", review.GitHubReviewPayload{
		Event: "COMMENT",
		Body:  "Bad review",
		Comments: []review.GitHubReviewComment{
			{Path: "a.go", Side: "RIGHT", Line: 99, Body: "Out of hunk"},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "422") {
		t.Fatalf("expected 422 Unprocessable Entity for out-of-hunk comment, got %v", err)
	}
}
