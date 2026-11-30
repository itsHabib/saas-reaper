<!-- reaper-work:v1 -->
# Work: Customer-owned incident escalation specimen

Work-ID: incident-escalation-specimen
Status: active
Subject: git:e6e760d17323e46058d4a830e02ca7c62776d0d0
Stop-at: reviewed-change

## Outcome

An in-repository, customer-owned Go incident-escalation specimen accepts
PagerDuty Events API v2 events, deduplicates them into incidents, climbs a
declared escalation ladder on a durable timer that survives restarts, resolves
on-call responders from declared rotations and overrides, pages them over signed
webhooks and SMTP using a planned incident snapshot with a bounded retry
schedule and append-only audit, and proves its compatibility against a real,
unmodified Prometheus Alertmanager.

## Preserve

- The feature-flags, webhook-delivery, audit-ledger, notification-routing, and ingress-tunnel specimens stay behaviorally unchanged.
- `internal/factory/validate.go` continues to reject every capability other than `feature-flags`.
- Policy, on-call resolution, HTTP transport, persistence, and worker mechanisms remain one-way layers with consumer-owned interfaces.
- Management and incident-read credentials stay separate; the audit actor comes from the server principal, the routing key, or the timer, never request JSON.
- Proof traffic stays on the local machine: invariants on loopback ports `1930x` (disjoint from `ingress-tunnel` `1950x`), and the demo on one private container network with no published port.

## Change

- `specimens/incident-escalation/`: add the independent Go module, planned incident notification snapshot columns, `1930x` loopback port allocation, container-native Alertmanager demo, invariant probes, and scoped checks.
- `scripts/setup.sh`: install the new specimen's pinned dependencies.
- `scripts/check.sh`: include the new module in the root verification floor.
- `Makefile`: expose incident demo, invariant, and complete specimen proof targets with `setup` prerequisites.
- `.gitignore`: keep the demo's container scratch directory out of the repository proof.
- `.github/workflows/ci.yml`: run the Docker-backed compatibility proof and the loopback invariants in a dedicated job.
- `README.md`: describe the incident-escalation specimen, its Alertmanager proof, and its documented gaps.
- `REAPER.yaml`: declare the incident-escalation specimen in the capability manifest.
- `AGENTS.md`: record the incident-escalation specimen's commands and change recipe.
- `CLAUDE.md`: keep the paired agent guide byte-identical with `AGENTS.md`.
- `WORK.md`: bind this exact task, proof, and stop boundary to `origin/main`.

## Prove

- Green: `make check` passes with nested Go race tests, strict lint, shell format, shellcheck, and boundary checks.
- Green: `make incident-invariants` proves loopback Alertmanager ingest, dedup, escalation timer durability across restart, transport error redaction, and token separation on `1930x`.
- Green: `make incident-demo` proves unmodified Prometheus Alertmanager compatibility in CI.
- Red: a retry after incident escalation or resolution preserves the planned incident snapshot rather than sending mutated state, and raw destination URLs or SMTP replies never reach the audit read surface.

## Stop

- Stop if the nested module requires root import coupling, a `go.work`, or factory capability changes.
- Stop before any non-loopback proof dependency or external infrastructure.

## Evidence

- Verified: nested `make check` and `make invariants` pass locally with race detection, strict linting, and the planned incident snapshot regression test.
- Verified: loopback ports moved from `1950x` to `1930x` to eliminate any overlap with `ingress-tunnel`.

## Handoff

- Last: rebased onto `main` after #5, #6, and #7, snapshotted incident state on planned notifications, and moved loopback ports to `1930x`.
- Next: verify green GitHub Actions checks (including Docker Alertmanager `incident-demo`) on PR #8 and merge onto `main`.
