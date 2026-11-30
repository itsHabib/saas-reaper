#!/usr/bin/env bash
# Shared local-proof harness for the code-review specimen.
# Sourced by demo.sh and invariants.sh; starts nothing on its own.

set -euo pipefail

specimen_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
work_dir=$(mktemp -d)
webhook_secret=${webhook_secret:-proof-webhook-secret-19610}
admin_token=${admin_token:-proof-admin-token-19610}
read_token=${read_token:-proof-read-token-19610}
github_token=${github_token:-proof-gh-token-19610}
admin_actor=${admin_actor:-proof-operator}
proof_label=${proof_label:-code-review proof}
review_port=${review_port:-19610}
github_port=${github_port:-19611}
db_path="$work_dir/reaper-review.db"
pids=()
reaper_pid=''

unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy
export NO_PROXY=127.0.0.1,localhost
export no_proxy=$NO_PROXY

review_url="http://127.0.0.1:$review_port"
github_url="http://127.0.0.1:$github_port"

print_logs() {
  local artifact
  for artifact in "$work_dir"/*.log; do
    if [[ ! -f "$artifact" ]]; then
      continue
    fi
    echo "--- ${artifact##*/}" >&2
    sed -n '1,120p' "$artifact" >&2
  done
}

terminate_pid() {
  local pid=$1
  local guard_pid
  if [[ -z "$pid" ]] || ! kill -0 "$pid" 2> /dev/null; then
    if [[ -n "$pid" ]]; then
      wait "$pid" 2> /dev/null || true
    fi
    return
  fi
  kill "$pid" 2> /dev/null || true
  (
    sleep 3
    kill -9 "$pid" 2> /dev/null || true
  ) &
  guard_pid=$!
  wait "$pid" 2> /dev/null || true
  kill "$guard_pid" 2> /dev/null || true
  wait "$guard_pid" 2> /dev/null || true
}

cleanup() {
  local pid
  for pid in ${pids[@]+"${pids[@]}"}; do
    terminate_pid "$pid"
  done
  if [[ "$work_dir" == /tmp/* || "$work_dir" == /var/folders/* ]]; then
    rm -rf -- "$work_dir"
  fi
}

finish() {
  local status=$?
  trap - EXIT
  if [[ "$status" -ne 0 ]]; then
    print_logs
  fi
  cleanup
  exit "$status"
}

fail() {
  echo "$proof_label failed: $1" >&2
  exit 1
}

require_free_ports() {
  local port
  for port in "$@"; do
    if bash -c "exec 3<>/dev/tcp/127.0.0.1/$port" 2> /dev/null; then
      fail "loopback port $port is already in use"
    fi
  done
}

build_binaries() {
  cd "$specimen_dir"
  GOTOOLCHAIN=local GOPROXY=off go build -o "$work_dir/reaper-review" ./cmd/reaper-review
  GOTOOLCHAIN=local GOPROXY=off go build -o "$work_dir/mock-github" ./cmd/mock-github
}

wait_until() {
  local attempts=$1
  local message=$2
  shift 2
  local _
  for _ in $(seq 1 "$attempts"); do
    if "$@" > /dev/null 2>&1; then
      return 0
    fi
    sleep 0.05
  done
  if [[ -n "$message" ]]; then
    fail "$message"
  fi
  return 1
}

health_ok() {
  curl --fail --silent "$1/healthz"
}

boot_mock_github() {
  MOCK_GITHUB_ADDR="127.0.0.1:$github_port" \
    "$work_dir/mock-github" > "$work_dir/mock-github.log" 2>&1 &
  pids+=("$!")
  wait_until 100 "mock-github failed to start" health_ok "$github_url"
}

boot_reaper() {
  local studio_flag=${1:-0}
  local delay_ms=${2:-0}
  REAPER_LISTEN_ADDR="127.0.0.1:$review_port" \
    REAPER_DB_PATH="$db_path" \
    REAPER_WEBHOOK_SECRET="$webhook_secret" \
    REAPER_ADMIN_TOKEN="$admin_token" \
    REAPER_READ_TOKEN="$read_token" \
    REAPER_ADMIN_ACTOR="$admin_actor" \
    REAPER_GITHUB_BASE_URL="$github_url" \
    REAPER_GITHUB_TOKEN="$github_token" \
    REAPER_ENABLE_STUDIO="$studio_flag" \
    REAPER_PASS_DELAY_MS="$delay_ms" \
    "$work_dir/reaper-review" >> "$work_dir/reaper-review.log" 2>&1 &
  reaper_pid=$!
  pids+=("$reaper_pid")
  wait_until 100 "reaper-review failed to start" health_ok "$review_url"
}

stop_reaper() {
  terminate_pid "$reaper_pid"
  reaper_pid=''
}

sign_hmac() {
  local body_file=$1
  openssl dgst -sha256 -hmac "$webhook_secret" "$body_file" | awk '{print "sha256=" $NF}'
}

seed_mock_pr() {
  local payload_file=$1
  local status
  status=$(curl --silent --show-error --output /dev/null --write-out '%{http_code}' \
    --header 'Content-Type: application/json' \
    --data-binary @"$payload_file" \
    "$github_url/_mock/pulls")
  [[ "$status" == 200 ]] || fail "seeding mock PR returned $status"
}

send_webhook() {
  local event=$1
  local body_file=$2
  local sig=$3
  local wait_hdr=${4:-0}
  local out_file=${5:-/dev/null}
  curl --silent --show-error --output "$out_file" --write-out '%{http_code}' \
    --header 'Content-Type: application/json' \
    --header "X-GitHub-Event: $event" \
    --header "X-Hub-Signature-256: $sig" \
    --header "X-Reaper-Wait: $wait_hdr" \
    --data-binary @"$body_file" \
    "$review_url/webhooks/github"
}

mock_state() {
  local repo=$1
  local pr=$2
  curl --fail --silent "$github_url/_mock/state?repo=$repo&pr=$pr"
}

read_get() {
  local path=$1
  local token=${2:-$read_token}
  curl --silent --show-error --header "Authorization: Bearer $token" "$review_url$path"
}

read_status() {
  local path=$1
  local token=${2:-}
  if [[ -n "$token" ]]; then
    curl --silent --output /dev/null --write-out '%{http_code}' \
      --header "Authorization: Bearer $token" "$review_url$path"
    return
  fi
  curl --silent --output /dev/null --write-out '%{http_code}' "$review_url$path"
}

admin_post_status() {
  local path=$1
  local body=$2
  local token=${3:-}
  if [[ -n "$token" ]]; then
    curl --silent --output /dev/null --write-out '%{http_code}' \
      --header 'Content-Type: application/json' \
      --header "Authorization: Bearer $token" \
      --data-binary "$body" "$review_url$path"
    return
  fi
  curl --silent --output /dev/null --write-out '%{http_code}' \
    --header 'Content-Type: application/json' \
    --data-binary "$body" "$review_url$path"
}
