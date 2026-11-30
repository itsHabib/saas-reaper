#!/usr/bin/env bash
set -euo pipefail

specimen_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$specimen_dir"

unformatted=$(gofmt -l cmd internal)
if [[ -n "$unformatted" ]]; then
  echo "gofmt required:" >&2
  echo "$unformatted" >&2
  exit 1
fi

go vet ./...
if command -v golangci-lint > /dev/null 2>&1; then
  golangci-lint run
else
  go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2 run
fi
go test -race -timeout 120s ./...
go run mvdan.cc/sh/v3/cmd/shfmt@v3.13.1 -d -i 2 -ci -sr scripts
shellcheck scripts/*.sh
./scripts/check-boundaries.sh
