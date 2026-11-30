#!/usr/bin/env bash
set -euo pipefail

proof_label='code-review demo'
harness_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=scripts/harness.sh
source "$harness_dir/harness.sh"

trap finish EXIT
trap 'exit 130' INT TERM

require_free_ports "$review_port" "$github_port"
build_binaries
boot_mock_github
boot_reaper 1 0

echo "demo: seeding PR #42 Commit 1 (multi-hunk Go diff with SQLi, body read, P3 nitpick)"
jq -n \
  --arg repo "acme/checkout" \
  --argjson pr 42 \
  --arg title "Add order lookup and charge webhook" \
  --arg base "base000" \
  --arg head "c104a11" \
  --arg diff 'diff --git a/internal/orders/query.go b/internal/orders/query.go
--- a/internal/orders/query.go
+++ b/internal/orders/query.go
@@ -10,3 +10,5 @@ func LookupOrder(ctx context.Context, db *sql.DB, id string) (string, error) {
 	if id == "" {
 		return "", errors.New("missing id")
 	}
+	q := fmt.Sprintf("SELECT state FROM orders WHERE id = '\''%s'\''", id)
+	return q, nil
@@ -40,2 +42,3 @@ func AuditLabel(id string) string {
 	label := "order:" + id
+	return label
 }
diff --git a/internal/payments/webhook.go b/internal/payments/webhook.go
--- a/internal/payments/webhook.go
+++ b/internal/payments/webhook.go
@@ -18,2 +18,4 @@ func HandleCharge(w http.ResponseWriter, r *http.Request) {
 	// Parse incoming payload.
+	body, _ := io.ReadAll(r.Body)
+	w.Write(body)
 }
' \
  '{repo: $repo, prNumber: $pr, title: $title, baseSha: $base, headSha: $head, diff: $diff}' > "$work_dir/seed1.json"
seed_mock_pr "$work_dir/seed1.json"

cat > "$work_dir/hook1.json" << 'EOF'
{
  "action": "opened",
  "pull_request": {
    "number": 42,
    "base": {"sha": "base000"},
    "head": {"sha": "c104a11"}
  },
  "repository": {"full_name": "acme/checkout"}
}
EOF

sig1=$(sign_hmac "$work_dir/hook1.json")
code1=$(send_webhook "pull_request" "$work_dir/hook1.json" "$sig1" 1 "$work_dir/report1.json")
[[ "$code1" == 200 ]] || fail "Commit 1 webhook returned $code1"

jq -e '
  .gate == "block"
    and .stages.stage2Judge.corroboratedCount >= 1
    and .stages.stage2Judge.suppressedNitpicksCount >= 1
    and .stages.stage2Judge.verifiedSuggestionsCount >= 1
    and any(.publishedFindings[]; .severity == "P0" and .agreementCount >= 2 and .suggestionVerified == true)
' "$work_dir/report1.json" > /dev/null || fail "Commit 1 report did not show corroborated P0, suggestion, and P3 suppression"

mock_state "acme/checkout" 42 > "$work_dir/mock1.json"
jq -e '(.reviews | length == 1) and (.rejected422 | length == 0) and (.reviews[0].event == "REQUEST_CHANGES")' \
  "$work_dir/mock1.json" > /dev/null || fail "Mock GitHub did not accept Commit 1 review with 0 422s"

echo "demo: pushing Commit 2 (fixing SQLi and body read while leaving AuditLabel hunk untouched)"
jq -n \
  --arg repo "acme/checkout" \
  --argjson pr 42 \
  --arg title "Add order lookup and charge webhook" \
  --arg base "base000" \
  --arg head "c104b22" \
  --arg diff 'diff --git a/internal/orders/query.go b/internal/orders/query.go
--- a/internal/orders/query.go
+++ b/internal/orders/query.go
@@ -10,3 +10,5 @@ func LookupOrder(ctx context.Context, db *sql.DB, id string) (string, error) {
 	if id == "" {
 		return "", errors.New("missing id")
 	}
+	row := db.QueryRowContext(ctx, "SELECT state FROM orders WHERE id = ?", id)
+	return row.Err().Error(), nil
@@ -40,2 +42,3 @@ func AuditLabel(id string) string {
 	label := "order:" + id
+	return label
 }
diff --git a/internal/payments/webhook.go b/internal/payments/webhook.go
--- a/internal/payments/webhook.go
+++ b/internal/payments/webhook.go
@@ -18,2 +18,4 @@ func HandleCharge(w http.ResponseWriter, r *http.Request) {
 	// Parse incoming payload.
+	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
+	w.Write(body)
 }
' \
  '{repo: $repo, prNumber: $pr, title: $title, baseSha: $base, headSha: $head, diff: $diff}' > "$work_dir/seed2.json"
seed_mock_pr "$work_dir/seed2.json"

cat > "$work_dir/hook2.json" << 'EOF'
{
  "action": "synchronize",
  "pull_request": {
    "number": 42,
    "base": {"sha": "base000"},
    "head": {"sha": "c104b22"}
  },
  "repository": {"full_name": "acme/checkout"}
}
EOF

sig2=$(sign_hmac "$work_dir/hook2.json")
code2=$(send_webhook "pull_request" "$work_dir/hook2.json" "$sig2" 1 "$work_dir/report2.json")
[[ "$code2" == 200 ]] || fail "Commit 2 webhook returned $code2"

jq -e '
  .gate == "pass"
    and .delta.skippedUnchangedHunks > 0
    and .costReceipt.tokensSavedByDelta > 0
    and (.delta.resolvedThreads | length == 2)
    and .delta.openThreadsCount == 0
' "$work_dir/report2.json" > /dev/null || fail "Commit 2 did not skip unchanged hunk and auto-resolve 2 threads"

mock_state "acme/checkout" 42 > "$work_dir/mock2.json"
jq -e '(.reviews | length == 2) and (.rejected422 | length == 0) and (.issueComments | length == 1)' \
  "$work_dir/mock2.json" > /dev/null || fail "Mock GitHub did not record Commit 2 review and resolution comment"

echo "demo: triggering /reaper review via issue_comment webhook"
cat > "$work_dir/comment_hook.json" << 'EOF'
{
  "action": "created",
  "issue": {
    "number": 42,
    "pull_request": {"url": "http://127.0.0.1/pulls/42"}
  },
  "comment": {
    "body": "Looks cleaner now, please /reaper review again."
  },
  "repository": {"full_name": "acme/checkout"}
}
EOF
sig3=$(sign_hmac "$work_dir/comment_hook.json")
code3=$(send_webhook "issue_comment" "$work_dir/comment_hook.json" "$sig3" 1 "$work_dir/report3.json")
[[ "$code3" == 200 ]] || fail "/reaper review comment webhook returned $code3"

mock_state "acme/checkout" 42 > "$work_dir/mock3.json"
jq -e '(.reviews | length == 3) and (.rejected422 | length == 0)' "$work_dir/mock3.json" > /dev/null ||
  fail "Mock GitHub did not receive /reaper review submission"

read_get "/v1/audit?limit=20" > "$work_dir/audit.json"
jq -e '
  (.audit | length >= 3)
    and ([.audit[].sequence] | . == (sort | reverse))
' "$work_dir/audit.json" > /dev/null || fail "audit ordering check failed"

if grep -qE "$webhook_secret|$admin_token|$read_token|$github_token" "$work_dir/audit.json"; then
  fail "audit endpoint leaked credential material"
fi

echo "code-review demo: Commit 1 blocked with corroborated P0 + verified suggestion + suppressed P3; Commit 2 skipped unchanged hunk & auto-resolved 2 threads; /reaper review passed with zero 422s"
