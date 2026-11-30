<!-- reaper-work:v1 -->
# Work: Code-review golden specimen

Work-ID: code-review-specimen
Status: active
Subject: git:143facdf441c3853fb68be9f8381102e1c8342b0
Stop-at: reviewed-change

## Outcome

Ship a customer-owned pull-request code-review golden specimen under
`specimens/code-review/` with verified GitHub webhook HMAC ingestion, three-way
credential separation, zero-422 diff hunk coordinate resolution, SQLite
incremental hunk caching with hunk-scoped thread resolution, stale-head
cancellation, a three-stage review cascade (zero-token guards, parallel
specialist passes, and a corroboration Signal Judge), an opt-in light-mode
Review and Cost-Reaper Studio, and loopback-only demo and invariant proofs.

## Preserve

- All six existing golden specimens (`feature-flags`, `webhook-delivery`, `audit-ledger`, `notification-routing`, `incident-escalation`, and `ingress-tunnel`) and factory compatibility pins (`Capability == "feature-flags"`) stay untouched.
- Root `AGENTS.md` and `CLAUDE.md` remain byte-identical.
- Loopback proof ports (`1961x`) stay disjoint from all other specimens (`1808x`, `1930x`, `1940x`, `1950x`, `1960x`), with zero external runtime network calls.

## Change

- `specimens/code-review/`: Go + SQLite PR review engine, wire-strict mock GitHub server, opt-in light-mode Studio UI, unit tests, and loopback proof scripts.
- `Makefile`: add `review-demo`, `review-invariants`, and `review-proof` targets.
- `scripts/setup.sh`: download pinned module dependencies for `specimens/code-review`.
- `scripts/check.sh`: include `make -C specimens/code-review check` in the fast verification floor.
- `.github/workflows/ci.yml`: cache `specimens/code-review/go.sum` and run the `review-proof` loopback CI job.
- `REAPER.yaml`: register `code-review` under `specimens`.
- `AGENTS.md`: document `specimens/code-review` commands and change recipe.
- `CLAUDE.md`: keep byte-identical with `AGENTS.md`.
- `README.md`: index all seven golden specimens and document `specimens/code-review`.
- `WORK.md`: bind active work contract and verification evidence to `origin/main`.

## Prove

- Green: `make check`, `make review-demo`, and `make review-invariants` pass across all seven specimens with race detection, `golangci-lint`, `shellcheck`, `shfmt`, `actionlint`, boundary checks, and `gitleaks`.
- Red: tampered or missing webhook HMAC and cross-used admin/read bearer tokens return 401; out-of-hunk review comments are rejected with 422 by the wire-strict mock GitHub server unless promoted by the coordinate resolver; superseded SHA-1 runs abort without publishing stale reviews.

## Stop

- Do not modify factory catalog or validation rules in `internal/factory/` during this golden-specimen slice.
- Stop before provisioning any external infrastructure or outbound SaaS telemetry.

## Evidence

- Verified: root `make check`, `make review-demo`, and `make review-invariants` pass across the combined seven-specimen tree with race detector and zero linter issues.
- Verified: blind browser and adversarial HTTP audit passed on the embedded light-mode Studio (`0` console errors, hunk-scoped thread retention, mobile `390px` layout, and `gitleaks` git history clean).

## Handoff

- Last: rebased `specimens/code-review` onto `main` after landing PRs #5–#8 and indexed all seven golden specimens in `README.md` and `REAPER.yaml`.
- Next: open the pull request, verify all eight GitHub Actions CI jobs pass green, and merge onto `main`.
