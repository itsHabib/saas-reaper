# Reaper Code Review Specimen

Customer-owned, single-binary Go + SQLite PR code review appliance with a 3-stage anti-noise cascade, zero-422 diff coordinate resolution, incremental Commit-1 -> Commit-2 hunk skipping & thread auto-resolution, stale-head cancellation, and an opt-in Light-Mode Studio (`REAPER_ENABLE_STUDIO=1`).

## Quick Start

```sh
make check
make demo
make invariants
```

Or run everything together:

```sh
make verify
```

## Architecture

- `internal/review`: Pure domain policy (diff parser, coordinate resolver, Stage 0 guards, delta planner, Stage 2 Signal Judge, HMAC verification, review coordinator). Imports zero transport or storage packages.
- `internal/passes`: Stage 1 parallel specialist passes (`logic-concurrency`, `security-boundaries`) in `offline-deterministic` or OpenAI-compatible `byo-llm` mode.
- `internal/githubwire`: Scoped GitHub REST v3 client and wire-strict Mock GitHub server (`422 Unprocessable Entity` on any out-of-hunk or cross-hunk comment).
- `internal/store/sqlite`: Single-file SQLite authority (`review_runs`, `reviewed_hunks`, `review_threads`, `audit_events`) committing state and audit atomically in one transaction.
- `internal/api`: HTTP surface enforcing 3-way credential separation (`REAPER_WEBHOOK_SECRET`, `REAPER_ADMIN_TOKEN`, `REAPER_READ_TOKEN`).
- `internal/studio`: Opt-in embedded Light-Mode Studio (`REAPER_ENABLE_STUDIO=1` only; `404` when unset).
