#!/usr/bin/env bash
set -euo pipefail

specimen_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$specimen_dir"

module=github.com/itsHabib/saas-reaper/specimens/code-review/internal
if rg -n -g '!**/*_test.go' "$module/(api|passes|githubwire|store|studio)" internal/review; then
  echo "policy boundary violation: internal/review imports a transport or mechanism" >&2
  exit 1
fi

if rg -n -g '!**/*_test.go' "$module/(api|passes|githubwire|store|studio)" internal/api internal/passes internal/githubwire internal/store internal/studio; then
  echo "boundary violation: transports and mechanisms may depend only on review policy" >&2
  exit 1
fi

if rg -n -g '!**/*_test.go' 'modernc\.org/sqlite' internal/review internal/api internal/passes internal/githubwire internal/studio; then
  echo "mechanism leak: only internal/store/sqlite may import sqlite" >&2
  exit 1
fi

echo "code-review boundary checks passed"
