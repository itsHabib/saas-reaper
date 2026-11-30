#!/usr/bin/env bash
set -euo pipefail

proof_label='code-review invariants'
harness_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=scripts/harness.sh
source "$harness_dir/harness.sh"

trap finish EXIT
trap 'exit 130' INT TERM

require_free_ports "$review_port" "$github_port"
build_binaries
boot_mock_github
# Boot WITHOUT REAPER_ENABLE_STUDIO and WITH 400ms Stage 1 delay to test supersession deterministically.
boot_reaper 0 400

echo "invariants: (1) HMAC verification & (2) 3-way credential separation"
cat > "$work_dir/ping.json" << 'EOF'
{"zen":"keep it simple"}
EOF
bad_hmac_code=$(curl --silent --output /dev/null --write-out '%{http_code}' \
  --header 'Content-Type: application/json' \
  --header 'X-GitHub-Event: ping' \
  --header 'X-Hub-Signature-256: sha256=deadbeef' \
  --data-binary @"$work_dir/ping.json" "$review_url/webhooks/github")
[[ "$bad_hmac_code" == 401 ]] || fail "tampered HMAC was not rejected with 401 (got $bad_hmac_code)"

bearer_on_hook=$(curl --silent --output /dev/null --write-out '%{http_code}' \
  --header 'Content-Type: application/json' \
  --header 'X-GitHub-Event: ping' \
  --header "Authorization: Bearer $admin_token" \
  --data-binary @"$work_dir/ping.json" "$review_url/webhooks/github")
[[ "$bearer_on_hook" == 401 ]] || fail "bearer token on webhook was not rejected with 401 (got $bearer_on_hook)"

[[ "$(admin_post_status /v1/reviews/trigger '{}' "$read_token")" == 401 ]] || fail "read token allowed on admin trigger"
[[ "$(admin_post_status /v1/reviews/trigger '{}' "$webhook_secret")" == 401 ]] || fail "webhook secret allowed on admin trigger"
[[ "$(admin_post_status /v1/reviews/trigger '{}' '')" == 401 ]] || fail "unauthenticated request allowed on admin trigger"

[[ "$(read_status /v1/reviews "$admin_token")" == 401 ]] || fail "admin token allowed on /v1/reviews"
[[ "$(read_status /v1/threads "$admin_token")" == 401 ]] || fail "admin token allowed on /v1/threads"
[[ "$(read_status /v1/audit "$admin_token")" == 401 ]] || fail "admin token allowed on /v1/audit"
[[ "$(read_status /v1/audit "$webhook_secret")" == 401 ]] || fail "webhook secret allowed on /v1/audit"
[[ "$(read_status /v1/audit '')" == 401 ]] || fail "unauthenticated request allowed on /v1/audit"

echo "invariants: (3) Studio returns 404 when REAPER_ENABLE_STUDIO is unset"
[[ "$(read_status / '')" == 404 ]] || fail "Studio UI reachable without REAPER_ENABLE_STUDIO=1"
[[ "$(read_status /studio/api/presets '')" == 404 ]] || fail "Studio presets reachable without REAPER_ENABLE_STUDIO=1"
[[ "$(admin_post_status /studio/api/analyze '{}' '')" == 404 ]] || fail "Studio analyze reachable without REAPER_ENABLE_STUDIO=1"

echo "invariants: (4) out-of-hunk finding promoted to summary with zero 422 rejections"
jq -n \
  --arg repo "acme/checkout" \
  --argjson pr 77 \
  --arg title "Signature update" \
  --arg base "b77" \
  --arg head "h77" \
  --arg diff 'diff --git a/internal/checkout/retry.go b/internal/checkout/retry.go
--- a/internal/checkout/retry.go
+++ b/internal/checkout/retry.go
@@ -15,3 +15,5 @@
-func RetryPayment(ctx context.Context, id string) error {
+func RetryPayment(ctx context.Context, id string, attempt int) error {
+	v := "retry" // TODO: remove verbose diagnostic marker once checkout telemetry confirms idempotency across retries
+	_ = v
 	return nil
 }
' \
  '{repo: $repo, prNumber: $pr, title: $title, baseSha: $base, headSha: $head, diff: $diff}' > "$work_dir/seed77.json"
seed_mock_pr "$work_dir/seed77.json"

ooh_code=$(curl --silent --show-error --output "$work_dir/ooh.json" --write-out '%{http_code}' \
  --header 'Content-Type: application/json' \
  --header "Authorization: Bearer $admin_token" \
  --data-binary '{"repo":"acme/checkout","prNumber":77,"baseSha":"b77","headSha":"h77","publish":true}' \
  "$review_url/v1/reviews/trigger")
[[ "$ooh_code" == 200 ]] || fail "out-of-hunk trigger returned $ooh_code"

jq -e '
  (.fileSummaryNotes | length >= 1)
    and .stages.stage2Judge.outOfHunkPromotedCount >= 1
    and .stages.stage2Judge.suppressedNitpicksCount >= 1
    and (.githubReviewPayload.comments | length == 0)
' "$work_dir/ooh.json" > /dev/null || fail "out-of-hunk note was not promoted cleanly or P3 nit was not suppressed"

mock_state "acme/checkout" 77 > "$work_dir/mock77.json"
jq -e '(.reviews | length == 1) and (.rejected422 | length == 0)' "$work_dir/mock77.json" > /dev/null ||
  fail "Mock GitHub rejected out-of-hunk review with 422"

echo "invariants: (5) stale-head supersession cancels SHA-1 and publishes only SHA-2"
jq -n \
  --arg repo "acme/checkout" \
  --argjson pr 88 \
  --arg title "Stale head test" \
  --arg base "b88" \
  --arg head "sha-1" \
  --arg diff 'diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1,2 +1,3 @@ package a
 func Ping() {
+	x := 1
 	_ = x
 }
' \
  '{repo: $repo, prNumber: $pr, title: $title, baseSha: $base, headSha: $head, diff: $diff}' > "$work_dir/seed88-1.json"
seed_mock_pr "$work_dir/seed88-1.json"

cat > "$work_dir/hook88-1.json" << 'EOF'
{
  "action": "opened",
  "pull_request": {"number": 88, "base": {"sha": "b88"}, "head": {"sha": "sha-1"}},
  "repository": {"full_name": "acme/checkout"}
}
EOF
sig88_1=$(sign_hmac "$work_dir/hook88-1.json")
code88_1=$(send_webhook "pull_request" "$work_dir/hook88-1.json" "$sig88_1" 0 "$work_dir/async1.json")
[[ "$code88_1" == 202 ]] || fail "async SHA-1 webhook returned $code88_1"

sleep 0.08
jq -n \
  --arg repo "acme/checkout" \
  --argjson pr 88 \
  --arg title "Stale head test" \
  --arg base "b88" \
  --arg head "sha-2" \
  --arg diff 'diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1,2 +1,3 @@ package a
 func Ping() {
+	safeValue := 2
 	_ = safeValue
 }
' \
  '{repo: $repo, prNumber: $pr, title: $title, baseSha: $base, headSha: $head, diff: $diff}' > "$work_dir/seed88-2.json"
seed_mock_pr "$work_dir/seed88-2.json"

cat > "$work_dir/hook88-2.json" << 'EOF'
{
  "action": "synchronize",
  "pull_request": {"number": 88, "base": {"sha": "b88"}, "head": {"sha": "sha-2"}},
  "repository": {"full_name": "acme/checkout"}
}
EOF
sig88_2=$(sign_hmac "$work_dir/hook88-2.json")
code88_2=$(send_webhook "pull_request" "$work_dir/hook88-2.json" "$sig88_2" 0 "$work_dir/async2.json")
[[ "$code88_2" == 202 ]] || fail "async SHA-2 webhook returned $code88_2"

wait_until_mock_review_count() {
  local count
  count=$(mock_state "acme/checkout" 88 | jq '.reviews | length' 2> /dev/null || echo 0)
  [[ "$count" -ge 1 ]]
}
wait_until 100 "SHA-2 review never reached mock GitHub" wait_until_mock_review_count
sleep 0.25

mock_state "acme/checkout" 88 > "$work_dir/mock88.json"
jq -e '(.reviews | length == 1) and (.reviews[0].commitId == "sha-2") and (.rejected422 | length == 0)' \
  "$work_dir/mock88.json" > /dev/null || fail "stale SHA-1 review leaked to GitHub or SHA-2 missing"

read_get "/v1/audit?limit=20" > "$work_dir/audit_before_restart.json"
jq -e 'any(.audit[]; .kind == "review.superseded" and .headSha == "sha-1" and .prNumber == 88)' \
  "$work_dir/audit_before_restart.json" > /dev/null || fail "review.superseded audit row missing for sha-1"

echo "invariants: (6) atomic SQLite durability across SIGTERM restart"
audit_snapshot=$(jq -cS '.audit' "$work_dir/audit_before_restart.json")
stop_reaper
boot_reaper 1 0

read_get "/v1/audit?limit=20" > "$work_dir/audit_after_restart.json"
[[ "$(jq -cS '.audit' "$work_dir/audit_after_restart.json")" == "$audit_snapshot" ]] ||
  fail "audit rows changed across SIGTERM restart"

read_get "/v1/reviews?repo=acme/checkout&pr=77" > "$work_dir/reviews77.json"
jq -e '.reviews | length == 1 and .[0].headSha == "h77"' "$work_dir/reviews77.json" > /dev/null ||
  fail "review runs lost across SIGTERM restart"

# Prove hunk digest cache survived restart by re-sending the exact same diff for PR #88 sha-3.
restart_delta_code=$(curl --silent --show-error --output "$work_dir/restart_delta.json" --write-out '%{http_code}' \
  --header 'Content-Type: application/json' \
  --header "Authorization: Bearer $admin_token" \
  --data-binary '{"repo":"acme/checkout","prNumber":88,"baseSha":"b88","headSha":"sha-3","publish":false}' \
  "$review_url/v1/reviews/trigger")
[[ "$restart_delta_code" == 200 ]] || fail "post-restart delta trigger returned $restart_delta_code"
jq -e '.delta.skippedUnchangedHunks == 1' "$work_dir/restart_delta.json" > /dev/null ||
  fail "hunk digest cache did not survive SIGTERM restart"

echo "code-review invariants: HMAC, 3-way auth, studio gate, zero-422 out-of-hunk promotion, stale-head supersession, and SIGTERM durability all held"
