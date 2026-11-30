# SaaS Reaper

<p align="center">
  <img src="docs/assets/reaper.svg" alt="A goofy little armless reaper blob, its scythe leaning against it, beside a tombstone reading R.I.P. per-seat pricing" width="560">
</p>

SaaS Reaper composes customer choices into a complete, customer-owned SaaS
capability repository — and then it walks away. The generated service does not
call home, does not renew, and has no vendor left to outlive. This proof of
concept contains both sides of that bargain: the configurator/generator and
the original Go feature-flags golden specimen used to establish the behavior
and engineering boundary.

## Generate a product

Use the interactive configurator:

```sh
go run ./cmd/reaper new
```

Or open the local browser product and download the composed ZIP:

```sh
go run ./cmd/reaper serve
# open http://127.0.0.1:8090
```

Or generate deterministically from a recipe:

```sh
go run ./cmd/reaper catalog
go run ./cmd/reaper generate \
  --recipe recipes/go-sqlite-docker.yaml \
  --out /tmp/acme-flags
```

The customer chooses Go, TypeScript, or Python; SQLite, PostgreSQL, MongoDB,
or Couchbase; a deployment pack; and directory/ZIP delivery. Reaper validates
compatibility, renders only the selected mechanisms, and returns an independent repository
containing the service, infrastructure, `AGENTS.md`, `CLAUDE.md`, `DOMAIN.md`,
`WORK.md`, skills, receipt, checks, and demo. Generation never provisions
infrastructure and generated services do not call home.

Supported deployment packs are Docker Compose, AWS ECS/Fargate, AWS EC2, GCP
Cloud Run, and Kubernetes/Kustomize. Managed and multi-replica targets require
a shared authority (PostgreSQL, MongoDB, or Couchbase); unsafe SQLite
combinations are
rejected before rendering. Names must end with a letter or digit. The ECS pack
accepts at most 32 characters and rejects the reserved `internal-` prefix; the
Cloud Run pack requires 6–30 characters for its service account.

Run the factory proof:

```sh
make product-demo
```

## Golden specimens

| Capability | Specimen path | Protocol / verification referee | Runnable proof |
| --- | --- | --- | --- |
| Feature flags | `.` (root) + factory packs | OpenFeature OFREP 0.3.0 Go/TS/Python SDKs | `make demo` / `make product-demo` |
| Outbound webhook delivery | [`specimens/webhook-delivery`](specimens/webhook-delivery) | Official Standard Webhooks Go/JS/Python verifiers | `make webhook-proof` |
| Tamper-evident audit ledger | [`specimens/audit-ledger`](specimens/audit-ledger) | Independent zero-shared-code Python SHA-256 chain verifier | `make audit-proof` |
| Notification routing | [`specimens/notification-routing`](specimens/notification-routing) | `emersion/go-smtp` server + Slack incoming-webhook receiver | `make notification-proof` |
| Incident escalation & paging | [`specimens/incident-escalation`](specimens/incident-escalation) | Unmodified Prometheus Alertmanager (Events API v2) + Standard Webhooks + SMTP | `make incident-proof` |
| Ingress tunnel | [`specimens/ingress-tunnel`](specimens/ingress-tunnel) | Multiplexed WebSocket/yamux edge + Terraform AWS/GCP packs | `make tunnel-proof` |
| Pull-request code review | [`specimens/code-review`](specimens/code-review) | Wire-strict GitHub REST Reviews `422` hunk validator + HMAC + incremental delta | `make review-proof` |

The root Go service remains the first customer-owned specimen. It asks whether
a small SaaS capability can arrive runnable, understandable, and safe for an
agent to adapt to a customer's domain.

Prerequisites: Go 1.25 or newer, Node.js 24 or newer with npm, Python 3.11 or
newer, Bash, ShellCheck, `curl`, `jq`, and `rsync`. The product demo also uses
Docker Compose, Terraform 1.8 or newer, and `unzip`. The golden demo binds
loopback port `18080` and uses a temporary database. Go-pinned tooling supplies
the remaining linters.

Run the complete demo:

```sh
make demo
```

The command installs pinned Go, TypeScript, and Python dependencies, starts the appliance against a temporary SQLite database, publishes one flag, and proves the same OpenFeature evaluation from all three consumer languages for a rule match, rollout match, and rollout miss.

Run the validation floor:

```sh
make check
```

The webhook-delivery specimen lives in
[`specimens/webhook-delivery`](specimens/webhook-delivery). Outbound webhook
delivery fits the Reaper's selection rule unusually well: it is sold like
infrastructure even though the essential product is an HTTP POST, an HMAC
signature, durable state, and a bounded retry loop. The independent nested Go
module keeps that capability adjacent to the future factory source without
pretending the factory supports it today—`validate.go` still rejects every
capability except `feature-flags`. Its local proof sends real deliveries to
receivers using the official Standard Webhooks Go, JavaScript, and Python
verifier libraries, including a signature-tamper rejection in each language.
The receivers also compare Base64 of the received body to the literal fixture,
so equivalent JSON reserialization cannot satisfy the exact-byte proof.

Run the webhook proofs without external runtime traffic:

```sh
make setup # install the pinned verifier libraries once
make webhook-demo
make webhook-invariants
# static checks plus both runnable proofs
make webhook-proof
```

The audit-ledger specimen lives in
[`specimens/audit-ledger`](specimens/audit-ledger). Hosted audit-log products
charge per event for an append-only store whose essential mechanism is a
sequence number, a SHA-256 hash chain, and an export. The independent nested
Go module ingests events idempotently, chains each tenant's entries inside one
SQLite transaction, enforces append-only with database triggers, scopes the
read token to configured tenants, and streams an NDJSON export. Its proof is
an independent Python verifier that shares no code with the service: it
recomputes the whole chain from the documented canonical encoding, agrees with
the service head, and names the exact sequence where a tampered export breaks.
The chain detects tampering; it is not a notarized timestamp, and the factory
still generates only `feature-flags`.

Run the audit ledger proofs on loopback:

```sh
make audit-demo
make audit-invariants
# static checks plus both runnable proofs
make audit-proof
```

The notification-routing specimen lives in
[`specimens/notification-routing`](specimens/notification-routing). Hosted
notification routers charge per message for template substitution and a fan-out
loop over transports the customer already owns and already pays for, so the
capability meets the same selection rule. The specimen defines templates per
channel, stores recipients with per-channel addresses and preferences, fans one
send out to every channel a recipient allows, deduplicates re-sends by
idempotency key, and audits every attempt. It speaks two open wire protocols —
SMTP to the customer's own relay and Slack-compatible incoming webhooks — behind
one narrow transport seam, and it too leaves the factory untouched.

Its demo delivers into `emersion/go-smtp`, a real third-party SMTP server
implementation, and asserts the rendered subject and body a real mail parser
produced. That proves a complete SMTP transaction against an independent
implementation, not deliverability: TLS with a public relay, provider
authentication, and DKIM/SPF alignment stay outside the proof, as
`specimens/notification-routing/README.md` records.

Run the notification proofs without external runtime traffic:

```sh
make notification-demo
make notification-invariants
# static checks plus both runnable proofs
make notification-proof
```

The incident-escalation specimen lives in
[`specimens/incident-escalation`](specimens/incident-escalation). Incident
paging is sold per seat as though the hard part were the pager, when the
essential product is a durable escalation timer, an on-call rotation
calculation, a bounded retry loop, and an append-only journal. Its
compatibility claim is proven against a real, unmodified Prometheus
Alertmanager container whose ordinary `pagerduty_configs` receiver points at
the specimen's PagerDuty Events API v2 ingest endpoint: Alertmanager opens one
incident with its own hashed dedup key, a repeat notification opens no second
incident, the responder's signed page is accepted by the official Standard
Webhooks Go verifier and rejected after one tampered character, a real SMTP
server receives the email page, and Alertmanager's resolve closes the same
incident. Its escalation timer is a durable column rather than an in-memory
timer, so killing and rebooting the service on the same database with the clock
advanced still fires the escalation. Voice, SMS, a mobile app, and a UI remain
documented gaps, and the factory still generates feature-flag services only.

```sh
make incident-demo        # needs a Docker daemon
make incident-invariants  # loopback only, no container runtime
make incident-proof
```

The ingress-tunnel specimen lives in
[`specimens/ingress-tunnel`](specimens/ingress-tunnel). Hosted tunnels are the
purest case of the selection rule: the product is a persistent connection, a
multiplexer, and a host-based router, priced per seat, while the thing actually
being sold is the prerequisite of a public address, wildcard DNS, and a
certificate. The specimen ships that prerequisite as an AWS Terraform pack that
builds the server and a pinned Caddy on your machine, stands up one small host
behind an Elastic IP with the claims database on its own volume, writes the apex
and wildcard records, mints both API tokens, lets Caddy obtain and renew a
wildcard certificate through Route 53, and gates the control port and the edge
port with separate allowlists. One apply, one claim per developer, one static
agent binary. The independent nested Go module keeps the capability adjacent to
the future factory source without pretending the factory supports it
today—`validate.go` still rejects every capability except `feature-flags`.

Every edge request is one structured access line and one Prometheus series on
a loopback-only diagnostics listener, with pprof behind an explicit gate, and
the pack ships the server and Caddy access logs to CloudWatch.

Its local proof runs entirely on loopback: two subdomains, two agents, one
server; bodies, streamed chunks, and WebSocket upgrades pass end to end, and the
invariant harness holds isolation, credential gating, authority separation,
supersession, restart durability, revocation, and audit integrity. The AWS pack
is validated with Terraform's own formatter and validator plus the cross-compile
it performs on apply; it is never applied by the proof.

Run the tunnel proofs without external runtime traffic:

```sh
make tunnel-demo
make tunnel-invariants
make tunnel-deploy-check
# static checks plus all three
make tunnel-proof
```

The code-review specimen lives in
[`specimens/code-review`](specimens/code-review). Hosted pull-request review
bots charge per developer seat to verify a webhook HMAC, fetch a unified diff,
run prompt passes, and post back to GitHub's Reviews API—routing proprietary
source code through a third-party vendor and re-reviewing unchanged files on
every push. The specimen ships a single Go binary and SQLite store with
three-way credential separation, an exact unified-diff hunk coordinate resolver
that prevents out-of-hunk `422` review failures, SHA-256 hunk caching for
incremental delta-only re-reviews and hunk-scoped thread resolution, stale-head
cancellation when newer commits arrive mid-flight, a three-stage review cascade
(zero-token deterministic diff guards, parallel specialist passes with
bring-your-own model or offline deterministic execution, and a corroboration
Signal Judge that strips style nitpicks and verifies `suggestion` indentation),
plus an opt-in light-mode PR Review and Cost-Reaper Studio behind
`REAPER_ENABLE_STUDIO=1`.

Run the code-review proofs on loopback without external network calls:

```sh
make review-demo
make review-invariants
# static checks plus both runnable proofs
make review-proof
```

## Frontier work contract

Every generated repository includes a tailored `WORK.md`: a compact active-work
packet with an exact generation subject, one outcome, protected invariants,
permitted paths, green and red proof obligations, stop conditions, evidence,
and a resumable handoff. It is deliberately not another agent manual.

`make work` validates the contract and emits a small JSON summary. `make check`
runs the same validation before language checks. See
[docs/work-contract.md](docs/work-contract.md) for the bounded schema and its
honesty limits.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for the executable option-extension
contract and concrete recipes for adding a language, database, deployment, or
delivery format. The catalog and template pack directories must agree exactly;
the complete render matrix and product demo prevent half-registered choices
from shipping.

The validation includes a bounded domain-adaptation control: in a temporary copy, it follows the shipped skill to approve `organization.plan`, updates only domain policy/docs/tests, and proves the new targeting rule without coupling API or storage. The shipped specimen remains unchanged.

Agent skills have one canonical body under `skills/`. Relative symlinks project them into `.agents/skills/` for Codex and `.claude/skills/` for Claude; validation fails if either projection is missing or drifted.

## Boundaries

```text
management HTTP ──┐
                  ▼
              internal/flags ──► store contract ──► SQLite
                  │
OFREP HTTP ───────┤
                  ▼
             snapshot contract ──► memory projection
```

- `internal/flags` owns flag validation, ordered rule evaluation, deterministic rollout policy, revision conflicts, and the narrow interfaces it consumes.
- `internal/api` translates management JSON and OFREP 0.3.0 HTTP. It does not decide flag behavior.
- `internal/store/sqlite` persists authoritative definitions and the append-only audit in one transaction.
- `internal/snapshot` serves copied, already-validated flags from memory.
- `cmd/reaper-flags/main.go` is the composition root.

Packages name the responsibility they own. Files name concrete concepts or operations. `model.go`, `types.go`, `utils.go`, and similar buckets are rejected by `scripts/check-boundaries.sh`, which also rejects `else` and inward dependency leaks.

## Evaluation contract

The OFREP base URL is environment-scoped:

```text
http://host:port/environments/{environment}
```

The standard provider appends `/ofrep/v1/evaluate/flags/{key}`. Dotted targeting attributes such as `organization.id` are flat evaluation-context keys on the wire, exactly as OpenFeature providers send them — never nested objects. Evaluation order is fixed:

1. A disabled flag returns its default variant.
2. Rules are checked in declaration order.
3. The optional rollout hashes `flag-key + NUL + targeting-value` with SHA-256 and maps the first unsigned 64 bits into 10,000 buckets.
4. A rollout miss returns the default variant.

The POC supports boolean and string flags, equality rules, `targetingKey`, and `organization.id`. The bounded surface and explicit exclusions are recorded in `REAPER.yaml`.

## Management contract

Publish a flag with optimistic concurrency:

```text
PUT /v1/environments/{environment}/flags/{key}
Authorization: Bearer $REAPER_ADMIN_TOKEN

{
  "expectedRevision": 0,
  "flag": { ... }
}
```

Creating requires revision `0`; updating requires the current revision. SQLite commits the new definition and its audit event atomically. The audit actor comes from the authenticated server principal in `REAPER_ADMIN_ACTOR`, never from request JSON. Evaluation uses a separate `REAPER_EVALUATION_TOKEN`.

## Honest POC boundary

The factory currently offers a CLI and a local browser configurator, not a
hosted multi-user control plane. It generates Go, TypeScript, and Python service
packs. Each pack is intentionally smaller than the root golden specimen: it
keeps the same evaluation and revision policy without the golden specimen's
separate in-memory read projection, and it serves only health, management
publish, the audit read, and OFREP single-flag evaluation. Flag listing and
OFREP bulk evaluation remain specimen-only; the gap is recorded in
`REAPER.yaml` and each generated README. Two cross-language harnesses in
`make product-demo` guard every generated SQLite service: one drives the real
OpenFeature Go, TypeScript, and Python clients through the specimen's scenario
table and the audit read, the other proves the store and API invariants
black-box — stale-revision rejection, one winner under concurrent creation,
authentication separation, one audit row per publish, and survival of
definitions and audit across a service restart. PostgreSQL and MongoDB packs
compile and check in the demo without a live database; the MongoDB packs
additionally carry a documented container-backed run of both harnesses
(`docs/mongodb-live-proof.md`).
Cloud templates are delivered for review
but are never applied by Reaper. Managed PostgreSQL and MongoDB instances, domains,
certificates, container registries, and secret values remain explicit customer
inputs.

The generated capability does not yet include an admin UI, client-side/local
evaluation, approvals, analytics, an identity provider, per-environment
credential scopes, token rotation, or a general rule language. Those are
post-proof product questions, not hidden promises.

## License

[MIT](LICENSE). The Reaper asks for nothing in return. It already took what
it came for.
