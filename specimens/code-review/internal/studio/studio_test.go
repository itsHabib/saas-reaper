package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/passes"
	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/store/sqlite"
)

type presetCatalog struct {
	Presets []presetEntry `json:"presets"`
}

type presetEntry struct {
	ID      string       `json:"id"`
	Repo    string       `json:"repo"`
	PRNum   int          `json:"prNumber"`
	Commit1 presetCommit `json:"commit1"`
	Commit2 presetCommit `json:"commit2"`
}

type presetCommit struct {
	SHA  string `json:"sha"`
	Diff string `json:"diff"`
}

func TestStudioPresetsAndIncrementalCommit2Replay(t *testing.T) {
	mux := setupStudioMux(t)
	assertUIAndPresetsLoaded(t, mux)
	catalog := loadCatalog(t, mux)
	p1 := catalog.Presets[0]

	rep1 := postAnalyze(t, mux, analyzeRequest{
		SessionID:    "test-sess",
		Repo:         p1.Repo,
		PRNumber:     p1.PRNum,
		HeadSHA:      p1.Commit1.SHA,
		MinSeverity:  "P2",
		ResetSession: true,
		Diff:         p1.Commit1.Diff,
	})
	if rep1.Gate != "block" || rep1.Stages.Stage2Judge.CorroboratedCount < 1 {
		t.Fatalf("expected blocking corroborated finding on commit 1, got gate=%s corroborated=%d", rep1.Gate, rep1.Stages.Stage2Judge.CorroboratedCount)
	}

	rep2 := postAnalyze(t, mux, analyzeRequest{
		SessionID:    "test-sess",
		Repo:         p1.Repo,
		PRNumber:     p1.PRNum,
		HeadSHA:      p1.Commit2.SHA,
		MinSeverity:  "P2",
		ResetSession: false,
		Diff:         p1.Commit2.Diff,
	})
	if rep2.Delta.SkippedUnchangedHunks == 0 || len(rep2.Delta.ResolvedThreads) < 4 {
		t.Fatalf("expected skipped hunks and >=4 resolved threads on commit 2, got %+v", rep2.Delta)
	}
	if rep2.Gate != "block" || rep2.Delta.OpenThreadsCount < 1 {
		t.Fatalf("expected untouched Hunk 3 http.Get thread to remain open and keep gate=block on commit 2, got gate=%s open=%d", rep2.Gate, rep2.Delta.OpenThreadsCount)
	}

	assertEmptyDiffReturns400AndFavicon200(t, mux)
	assertRemainingPresets(t, mux, catalog.Presets)
}

func assertEmptyDiffReturns400AndFavicon200(t *testing.T, mux *http.ServeMux) {
	t.Helper()
	favRec := httptest.NewRecorder()
	mux.ServeHTTP(favRec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/favicon.ico", nil))
	if favRec.Code != http.StatusOK {
		t.Fatalf("expected /favicon.ico 200, got %d", favRec.Code)
	}
	emptyBody, _ := json.Marshal(analyzeRequest{Repo: "acme/x", PRNumber: 1, Diff: "   "})
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/studio/api/analyze", bytes.NewReader(emptyBody)))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on empty diff, got %d", badRec.Code)
	}
}

func assertRemainingPresets(t *testing.T, mux *http.ServeMux, presets []presetEntry) {
	t.Helper()
	p2 := presets[1]
	ts1 := postAnalyze(t, mux, analyzeRequest{SessionID: "ts-sess", Repo: p2.Repo, PRNumber: p2.PRNum, HeadSHA: p2.Commit1.SHA, MinSeverity: "P2", ResetSession: true, Diff: p2.Commit1.Diff})
	if ts1.Gate != "block" || ts1.Stages.Stage2Judge.CorroboratedCount < 1 || ts1.Stages.Stage2Judge.VerifiedSuggestionsCount < 2 {
		t.Fatalf("expected corroborated IDOR + suggestions on ts commit 1, got %+v", ts1.Stages.Stage2Judge)
	}
	ts2 := postAnalyze(t, mux, analyzeRequest{SessionID: "ts-sess", Repo: p2.Repo, PRNumber: p2.PRNum, HeadSHA: p2.Commit2.SHA, MinSeverity: "P2", ResetSession: false, Diff: p2.Commit2.Diff})
	if ts2.Gate != "pass" || len(ts2.Delta.ResolvedThreads) < 3 {
		t.Fatalf("expected ts commit 2 pass with >=3 resolved threads, got gate=%s resolved=%d", ts2.Gate, len(ts2.Delta.ResolvedThreads))
	}

	p3 := presets[2]
	py1 := postAnalyze(t, mux, analyzeRequest{SessionID: "py-sess", Repo: p3.Repo, PRNumber: p3.PRNum, HeadSHA: p3.Commit1.SHA, MinSeverity: "P2", ResetSession: true, Diff: p3.Commit1.Diff})
	if py1.Gate != "block" || len(py1.PublishedFindings) < 3 {
		t.Fatalf("expected >=3 blocking findings on python preset, got %d", len(py1.PublishedFindings))
	}

	p4 := presets[3]
	torture := postAnalyze(t, mux, analyzeRequest{SessionID: "tor-sess", Repo: p4.Repo, PRNumber: p4.PRNum, HeadSHA: p4.Commit1.SHA, MinSeverity: "P2", ResetSession: true, Diff: p4.Commit1.Diff})
	if torture.Stages.Stage2Judge.SuppressedNitpicksCount < 2 || len(torture.FileSummaryNotes) < 1 {
		t.Fatalf("expected suppressed P3 nitpicks and out-of-hunk summary note on torture preset, got judge=%+v notes=%d", torture.Stages.Stage2Judge, len(torture.FileSummaryNotes))
	}
}

func setupStudioMux(t *testing.T) *http.ServeMux {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "studio.db"))
	if err != nil {
		t.Fatalf("sqlite.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	coord, err := review.NewCoordinator(store, passes.NewRunner(passes.Config{}), nil, nil)
	if err != nil {
		t.Fatalf("NewCoordinator failed: %v", err)
	}
	handler, err := New(coord)
	if err != nil {
		t.Fatalf("studio.New failed: %v", err)
	}
	mux := http.NewServeMux()
	handler.Register(mux)
	return mux
}

func assertUIAndPresetsLoaded(t *testing.T, mux *http.ServeMux) {
	t.Helper()
	uiRec := httptest.NewRecorder()
	mux.ServeHTTP(uiRec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if uiRec.Code != http.StatusOK || !strings.Contains(uiRec.Body.String(), "Cost-Reaper Studio") {
		t.Fatalf("unexpected UI response: %d", uiRec.Code)
	}
}

func loadCatalog(t *testing.T, mux *http.ServeMux) presetCatalog {
	t.Helper()
	presetsRec := httptest.NewRecorder()
	mux.ServeHTTP(presetsRec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/studio/api/presets", nil))
	if presetsRec.Code != http.StatusOK {
		t.Fatalf("presets status %d", presetsRec.Code)
	}
	var catalog presetCatalog
	if err := json.Unmarshal(presetsRec.Body.Bytes(), &catalog); err != nil {
		t.Fatalf("decode presets failed: %v", err)
	}
	if len(catalog.Presets) < 4 {
		t.Fatalf("expected 4 presets, got %d", len(catalog.Presets))
	}
	return catalog
}

func postAnalyze(t *testing.T, mux *http.ServeMux, req analyzeRequest) review.Report {
	t.Helper()
	body, _ := json.Marshal(req)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/studio/api/analyze", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("analyze failed: %d %s", rec.Code, rec.Body.String())
	}
	var rep review.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode report failed: %v", err)
	}
	return rep
}
