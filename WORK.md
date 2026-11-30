<!-- reaper-work:v1 -->
# Work: Customer-owned notification routing specimen

Work-ID: notification-routing-specimen
Status: active
Subject: git:b238c641e0838d29abb45027e5d5d009ae49fabb
Stop-at: reviewed-change

## Outcome

An in-repository, customer-owned Go notification-routing specimen defines
per-channel templates, stores recipients with per-channel addresses and
preferences, renders and fans one send out to every channel a recipient allows,
deduplicates re-sends by idempotency key, retries transient transport failures
on a bounded schedule, and persists an append-only attempt audit that local
runnable proofs verify against a real third-party SMTP server implementation
and a Slack-shape incoming-webhook receiver.

## Preserve

- The feature-flags, webhook-delivery, audit-ledger, and ingress-tunnel specimens stay behaviorally unchanged.
- `internal/factory/validate.go` continues to reject every capability other than `feature-flags`.
- Policy, HTTP transport, persistence, and worker mechanisms remain one-way layers with consumer-owned interfaces.
- Management and audit-read credentials stay separate; the configured principal supplies the audit actor.
- Demo and CI notification traffic stays on loopback ports `1940x` and no external infrastructure is provisioned.

## Change

- `specimens/notification-routing/`: add the independent Go module, both transport packages, SMTP and Slack-shape sink fixtures, local demo, invariant probes, and scoped checks.
- `Makefile`: expose notification demo, invariant, and complete specimen proof targets with `setup` prerequisites.
- `scripts/setup.sh`: install the nested specimen's pinned dependencies.
- `scripts/check.sh`: include the nested module in the root verification floor.
- `scripts/invariants.sh`: clear inherited `EXIT` trap inside the background reap-deadline subshell so `work_dir` is never removed mid-restart.
- `.github/workflows/ci.yml`: run the local-only notification transport and invariant proof and cache the new module sums.
- `REAPER.yaml`: declare the notification-routing specimen in the capability manifest.
- `README.md`: describe the notification-routing specimen, its selection principle, its runnable proof, and what that proof does not establish.
- `AGENTS.md`: record the notification-routing specimen's commands and proof obligations.
- `CLAUDE.md`: keep the paired agent guide byte-identical.
- `WORK.md`: bind this exact task, proof, and stop boundary to `origin/main`.

## Prove

- Green: `make check` passes with nested Go race tests, strict lint, shell format, shellcheck, and the specimen's own boundary script.
- Green: `make notification-demo` shows `emersion/go-smtp` parsing the rendered subject and body and the Slack-shape receiver validating the documented payload.
- Green: `make notification-invariants` proves render rejection, idempotency, honored preferences, retry auditing, restart durability, and token separation.
- Green: `make product-demo` remains unaffected by the nested module.
- Red: a send missing a template variable returns 400 and reaches no transport, a reused idempotency key delivers only once, a reused key with a different payload returns 409, and a forced audit insert failure cannot advance delivery state.

## Stop

- Stop if the nested module requires root import coupling, a `go.work`, or factory capability changes.
- Stop before any non-loopback proof dependency, vendor account, or external infrastructure.

## Evidence

- Verified: nested `make check`, `make demo`, and `make invariants` pass; the real SMTP server received the rendered notification and the Slack-shape receiver accepted the documented payload.
- Verified: the exhaustive delivery state walk pins 16 reachable durable states, covers both cancellation shapes, and reaches every terminal state.
- Verified: race tests cover the dispatcher continuing past a poisoned audit write, an unconfigured transport kind failing permanently, shutdown auditing, atomic audit rollback, and address redaction from the read authority.

## Handoff

- Last: rebased onto `main` after `webhook-delivery` (#5) and `audit-ledger` (#6), added `setup` prerequisites in `Makefile`, and cleared the inherited `EXIT` trap in `scripts/invariants.sh`.
- Next: verify green GitHub Actions checks on PR #7 and merge onto `main`.
