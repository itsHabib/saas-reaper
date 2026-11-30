.PHONY: setup work demo product-demo webhook-demo webhook-invariants webhook-proof \
	audit-demo audit-invariants audit-proof \
	notification-demo notification-invariants notification-proof \
	incident-demo incident-invariants incident-proof \
	review-demo review-invariants review-proof \
	check verify tunnel-demo tunnel-invariants tunnel-deploy-check tunnel-proof

setup:
	./scripts/setup.sh

work:
	@bash scripts/check-work.sh --json

demo: setup
	./scripts/demo.sh

product-demo: setup
	./scripts/product-demo.sh

webhook-demo: setup
	$(MAKE) -C specimens/webhook-delivery demo

webhook-invariants: setup
	$(MAKE) -C specimens/webhook-delivery invariants

webhook-proof: check webhook-demo webhook-invariants

audit-demo: setup
	$(MAKE) -C specimens/audit-ledger demo

audit-invariants: setup
	$(MAKE) -C specimens/audit-ledger invariants

audit-proof: check audit-demo audit-invariants

notification-demo: setup
	$(MAKE) -C specimens/notification-routing demo

notification-invariants: setup
	$(MAKE) -C specimens/notification-routing invariants

notification-proof: check notification-demo notification-invariants

incident-demo: setup
	$(MAKE) -C specimens/incident-escalation demo

incident-invariants: setup
	$(MAKE) -C specimens/incident-escalation invariants

incident-proof: check incident-demo incident-invariants

tunnel-demo: setup
	$(MAKE) -C specimens/ingress-tunnel demo

tunnel-invariants: setup
	$(MAKE) -C specimens/ingress-tunnel invariants

tunnel-deploy-check: setup
	$(MAKE) -C specimens/ingress-tunnel deploy-check

tunnel-proof: check tunnel-demo tunnel-invariants tunnel-deploy-check

review-demo: setup
	$(MAKE) -C specimens/code-review demo

review-invariants: setup
	$(MAKE) -C specimens/code-review invariants

review-proof: check review-demo review-invariants

check: setup
	./scripts/check.sh

verify: product-demo webhook-proof audit-proof notification-proof incident-proof tunnel-proof review-proof
