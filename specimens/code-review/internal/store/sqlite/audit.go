package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
)

func insertAuditTx(ctx context.Context, tx *sql.Tx, kind, actor, repo string, prNumber int, headSHA, detail, now string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO audit_events (kind, actor, repo, pr_number, head_sha, detail, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, kind, actor, repo, prNumber, headSHA, detail, now)
	if err != nil {
		return fmt.Errorf("insert audit event %s: %w", kind, err)
	}
	return nil
}

// ListAudit returns audit events ordered newest-first (sequence DESC).
func (s *Store) ListAudit(ctx context.Context, limit int) ([]review.AuditEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT sequence, kind, actor, repo, pr_number, head_sha, detail, created_at
		FROM audit_events
		ORDER BY sequence DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("query audit events: %w", err)
	}
	defer rows.Close()

	out := []review.AuditEvent{}
	for rows.Next() {
		var entry review.AuditEvent
		if err := rows.Scan(
			&entry.Sequence,
			&entry.Kind,
			&entry.Actor,
			&entry.Repo,
			&entry.PRNumber,
			&entry.HeadSHA,
			&entry.Detail,
			&entry.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan audit event: %w", err)
		}
		out = append(out, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audit events: %w", err)
	}
	return out, nil
}
