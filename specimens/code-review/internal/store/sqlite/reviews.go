package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
)

// LoadPRState reads previously reviewed hunk digests and currently open review threads.
func (s *Store) LoadPRState(ctx context.Context, scopeKey, repo string, prNumber int) (review.PRState, error) {
	digests, err := s.loadHunkDigests(ctx, scopeKey, repo, prNumber)
	if err != nil {
		return review.PRState{}, err
	}
	threads, err := s.ListThreads(ctx, scopeKey, repo, prNumber, "open")
	if err != nil {
		return review.PRState{}, err
	}
	return review.PRState{
		PriorDigests: digests,
		OpenThreads:  threads,
	}, nil
}

func (s *Store) loadHunkDigests(ctx context.Context, scopeKey, repo string, prNumber int) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT digest
		FROM reviewed_hunks
		WHERE scope_key = ? AND repo = ? AND pr_number = ?
	`, scopeKey, repo, prNumber)
	if err != nil {
		return nil, fmt.Errorf("query reviewed hunks: %w", err)
	}
	defer rows.Close()
	digests := make(map[string]bool)
	for rows.Next() {
		var digest string
		if err := rows.Scan(&digest); err != nil {
			return nil, fmt.Errorf("scan hunk digest: %w", err)
		}
		digests[digest] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate hunk digests: %w", err)
	}
	return digests, nil
}

// SaveCompletedRun commits the completed review report, hunk digests, thread updates, and audit
// events in a single atomic SQLite transaction.
func (s *Store) SaveCompletedRun(ctx context.Context, input review.SaveRunInput) (int64, error) {
	now := time.Now().UTC().Format(timeLayout)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin save completed run: %w", err)
	}
	defer tx.Rollback()

	runID, err := insertRunRow(ctx, tx, input, now)
	if err != nil {
		return 0, err
	}
	if err := upsertReviewedHunks(ctx, tx, input, now); err != nil {
		return 0, err
	}
	if err := resolveThreadsTx(ctx, tx, input.ResolvedThreads, now); err != nil {
		return 0, err
	}
	if err := insertOpenThreadsTx(ctx, tx, runID, input, now); err != nil {
		return 0, err
	}
	detail := fmt.Sprintf("gate=%s published=%d notes=%d suppressed=%d skipped_hunks=%d resolved=%d",
		input.Report.Gate,
		len(input.Report.PublishedFindings),
		len(input.Report.FileSummaryNotes),
		len(input.Report.SuppressedFindings),
		input.Report.Delta.SkippedUnchangedHunks,
		len(input.ResolvedThreads),
	)
	if err := insertAuditTx(ctx, tx, "review.completed", input.Actor, input.Report.Repo, input.Report.PRNumber, input.Report.HeadSHA, detail, now); err != nil {
		return 0, err
	}
	if len(input.ResolvedThreads) > 0 {
		resDetail := fmt.Sprintf("resolved %d thread(s)", len(input.ResolvedThreads))
		if err := insertAuditTx(ctx, tx, "threads.resolved", input.Actor, input.Report.Repo, input.Report.PRNumber, input.Report.HeadSHA, resDetail, now); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit completed run: %w", err)
	}
	return runID, nil
}

func insertRunRow(ctx context.Context, tx *sql.Tx, input review.SaveRunInput, now string) (int64, error) {
	res, err := tx.ExecContext(ctx, `
		INSERT INTO review_runs (scope_key, repo, pr_number, base_sha, head_sha, status, gate, gate_reason, report_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, input.ScopeKey, input.Report.Repo, input.Report.PRNumber, input.BaseSHA, input.Report.HeadSHA, input.Report.Status, input.Report.Gate, input.Report.GateReason, "{}", now)
	if err != nil {
		return 0, fmt.Errorf("insert review run: %w", err)
	}
	runID, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read inserted review run id: %w", err)
	}
	report := input.Report
	report.RunID = runID
	rawReport, err := json.Marshal(report)
	if err != nil {
		return 0, fmt.Errorf("marshal review report: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE review_runs SET report_json = ? WHERE id = ?`, string(rawReport), runID); err != nil {
		return 0, fmt.Errorf("update review report json: %w", err)
	}
	return runID, nil
}

func upsertReviewedHunks(ctx context.Context, tx *sql.Tx, input review.SaveRunInput, now string) error {
	for _, hunk := range input.ReviewedHunks {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO reviewed_hunks (scope_key, repo, pr_number, path, digest, head_sha, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (scope_key, repo, pr_number, path, digest)
			DO UPDATE SET head_sha = excluded.head_sha, updated_at = excluded.updated_at
		`, input.ScopeKey, input.Report.Repo, input.Report.PRNumber, hunk.Path, hunk.Digest, input.Report.HeadSHA, now); err != nil {
			return fmt.Errorf("upsert reviewed hunk: %w", err)
		}
	}
	return nil
}

func resolveThreadsTx(ctx context.Context, tx *sql.Tx, resolved []review.ResolvedThread, now string) error {
	for _, thr := range resolved {
		if _, err := tx.ExecContext(ctx, `
			UPDATE review_threads
			SET status = 'resolved', resolved_by_sha = ?, resolved_at = ?
			WHERE thread_id = ? AND status = 'open'
		`, thr.ResolvedBySHA, now, thr.ThreadID); err != nil {
			return fmt.Errorf("resolve thread %s: %w", thr.ThreadID, err)
		}
	}
	return nil
}

func insertOpenThreadsTx(ctx context.Context, tx *sql.Tx, runID int64, input review.SaveRunInput, now string) error {
	seq := 0
	for _, pub := range input.Report.PublishedFindings {
		seq++
		exists, err := openThreadExistsTx(ctx, tx, input.ScopeKey, input.Report.Repo, input.Report.PRNumber, pub.Path, pub.RuleKey, pub.Title)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		threadID := fmt.Sprintf("thr-%d-%d", runID, seq)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO review_threads (thread_id, scope_key, repo, pr_number, path, line, side, rule_key, title, severity, category, status, opened_by_sha, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'open', ?, ?)
		`, threadID, input.ScopeKey, input.Report.Repo, input.Report.PRNumber, pub.Path, pub.Line, pub.Side, pub.RuleKey, pub.Title, pub.Severity, pub.Category, input.Report.HeadSHA, now); err != nil {
			return fmt.Errorf("insert review thread: %w", err)
		}
	}
	for _, note := range input.Report.FileSummaryNotes {
		seq++
		exists, err := openThreadExistsTx(ctx, tx, input.ScopeKey, input.Report.Repo, input.Report.PRNumber, note.Path, note.RuleKey, note.Title)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		threadID := fmt.Sprintf("thr-%d-%d", runID, seq)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO review_threads (thread_id, scope_key, repo, pr_number, path, line, side, rule_key, title, severity, category, status, opened_by_sha, created_at)
			VALUES (?, ?, ?, ?, ?, ?, 'RIGHT', ?, ?, ?, ?, 'open', ?, ?)
		`, threadID, input.ScopeKey, input.Report.Repo, input.Report.PRNumber, note.Path, note.OriginalLine, note.RuleKey, note.Title, note.Severity, note.Category, input.Report.HeadSHA, now); err != nil {
			return fmt.Errorf("insert summary note thread: %w", err)
		}
	}
	return nil
}

func openThreadExistsTx(ctx context.Context, tx *sql.Tx, scopeKey, repo string, prNumber int, path, ruleKey, title string) (bool, error) {
	var count int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(1)
		FROM review_threads
		WHERE scope_key = ? AND repo = ? AND pr_number = ? AND path = ? AND status = 'open'
			AND ((? != '' AND rule_key = ?) OR (? = '' AND title = ?))
	`, scopeKey, repo, prNumber, path, ruleKey, ruleKey, ruleKey, title).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("check existing open thread: %w", err)
	}
	return count > 0, nil
}

// RecordSupersededRun writes a superseded review run and its audit event in one transaction.
func (s *Store) RecordSupersededRun(ctx context.Context, input review.SupersededRunInput) (int64, error) {
	now := time.Now().UTC().Format(timeLayout)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin superseded run: %w", err)
	}
	defer tx.Rollback()

	reason := "superseded by head " + input.SupersededBy
	res, err := tx.ExecContext(ctx, `
		INSERT INTO review_runs (scope_key, repo, pr_number, base_sha, head_sha, status, gate, gate_reason, report_json, created_at)
		VALUES (?, ?, ?, ?, ?, 'superseded', 'superseded', ?, '{}', ?)
	`, input.ScopeKey, input.Repo, input.PRNumber, input.BaseSHA, input.HeadSHA, reason, now)
	if err != nil {
		return 0, fmt.Errorf("insert superseded run: %w", err)
	}
	runID, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read superseded run id: %w", err)
	}
	if err := insertAuditTx(ctx, tx, "review.superseded", input.Actor, input.Repo, input.PRNumber, input.HeadSHA, reason, now); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit superseded run: %w", err)
	}
	return runID, nil
}

// ResetSession clears hunk digests and threads for a Studio session atomically with an audit entry.
func (s *Store) ResetSession(ctx context.Context, scopeKey, repo string, prNumber int, actor string) error {
	now := time.Now().UTC().Format(timeLayout)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin reset session: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM reviewed_hunks WHERE scope_key = ? AND repo = ? AND pr_number = ?`, scopeKey, repo, prNumber); err != nil {
		return fmt.Errorf("delete session hunks: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM review_threads WHERE scope_key = ? AND repo = ? AND pr_number = ?`, scopeKey, repo, prNumber); err != nil {
		return fmt.Errorf("delete session threads: %w", err)
	}
	if err := insertAuditTx(ctx, tx, "studio.reset", actor, repo, prNumber, "", "reset hunk cache and threads for "+scopeKey, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit reset session: %w", err)
	}
	return nil
}

// ListReviews returns persisted completed review reports ordered newest-first.
func (s *Store) ListReviews(ctx context.Context, repo string, prNumber, limit int) ([]review.Report, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT report_json
		FROM review_runs
		WHERE status = 'completed'
			AND (? = '' OR repo = ?)
			AND (? <= 0 OR pr_number = ?)
		ORDER BY id DESC
		LIMIT ?
	`, strings.TrimSpace(repo), strings.TrimSpace(repo), prNumber, prNumber, limit)
	if err != nil {
		return nil, fmt.Errorf("query review runs: %w", err)
	}
	defer rows.Close()

	out := []review.Report{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("scan review report: %w", err)
		}
		var rep review.Report
		if err := json.Unmarshal([]byte(raw), &rep); err != nil {
			return nil, fmt.Errorf("decode stored review report: %w", err)
		}
		out = append(out, rep)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate review runs: %w", err)
	}
	return out, nil
}

// ListThreads returns persistent review threads filtered optionally by scope, repo, PR, and status.
func (s *Store) ListThreads(ctx context.Context, scopeKey, repo string, prNumber int, status string) ([]review.ThreadRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT thread_id, scope_key, repo, pr_number, path, line, side, rule_key, title, severity, category, status, opened_by_sha, resolved_by_sha, created_at, resolved_at
		FROM review_threads
		WHERE (? = '' OR scope_key = ?)
			AND (? = '' OR repo = ?)
			AND (? <= 0 OR pr_number = ?)
			AND (? = '' OR status = ?)
		ORDER BY created_at DESC, thread_id ASC
	`, scopeKey, scopeKey, repo, repo, prNumber, prNumber, status, status)
	if err != nil {
		return nil, fmt.Errorf("query review threads: %w", err)
	}
	defer rows.Close()

	out := []review.ThreadRecord{}
	for rows.Next() {
		var rec review.ThreadRecord
		if err := rows.Scan(
			&rec.ThreadID,
			&rec.ScopeKey,
			&rec.Repo,
			&rec.PRNumber,
			&rec.Path,
			&rec.Line,
			&rec.Side,
			&rec.RuleKey,
			&rec.Title,
			&rec.Severity,
			&rec.Category,
			&rec.Status,
			&rec.OpenedBySHA,
			&rec.ResolvedBySHA,
			&rec.CreatedAt,
			&rec.ResolvedAt,
		); err != nil {
			return nil, fmt.Errorf("scan review thread: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate review threads: %w", err)
	}
	return out, nil
}
