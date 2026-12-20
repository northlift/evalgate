# EvalGate public narrative

EvalGate is a Kubernetes-native reference implementation for verifiable AI-agent
evaluation and release gating. Its default demo is fully synthetic and
deterministic: no GPU, paid model endpoint, cloud account or external credential
is required. A restricted worker executes trusted allowlisted fixtures and
returns raw observations without a verdict. A Go controller independently
verifies those observations, applies frozen policy and stores candidate-bound
evidence; a standalone gate re-validates exported evidence against the
canonical suite, policy and immutable release manifest before allowing
promotion.

The public record includes both releases and independent conformance audits.
v0.1.0 was withdrawn after a PARTIAL audit. v0.1.1 materially repaired the
first findings, but a fresh re-audit also returned PARTIAL, identifying residual
gaps in strict evidence validation, recovery durability, disposable-environment
safeguards, final-artifact hygiene, release-manifest binding, controlled
restoration testing, documentation consistency and post-publication
verification. v0.1.2 addressed those findings and added verification of
downloaded public release assets from a fresh cluster. A subsequent independent
audit of v0.1.2 returned PARTIAL with no P0/P1 functional blockers but found
residual P2 issues in scanner coverage, verification-failure status persistence,
documentation references and the boundary of the separate case-study draft.
v0.1.3 closed those findings without changing fixtures or thresholds; a
follow-up review caught a README asset-list omission that was corrected before
the final v0.1.3 publication. An independent Astra Medium Oracle audit of
v0.1.3 then returned PARTIAL with bounded qualification findings: harness
assertions could be disabled under optimized Python, the public README cleanup
did not first prove recorded cluster identity, and a stale local receipt
remained in the work area. v0.1.4 makes optimized-Python execution fail closed
with negative tests, records and re-verifies disposable cluster identity before
public cleanup, removes the stale local receipt, and retains all prior
engineering and release repairs without changing fixtures or thresholds.

The scope is deliberately narrow: EvalGate evaluates trusted synthetic
fixtures, is not a hostile-code sandbox, does not provide cryptographic signing
or production HA, and its evidence checksum is an integrity binding rather than
proof of exporter authenticity. Its engineering value is the separation of
execution, verification and gating; explicit trust boundaries; fail-closed
recovery and evidence checks; exact tested-image provenance in release
packaging; ownership-checked disposable test environments; and a reproducible
public CI and release-verification path. An [EvalGate audit and repair case
study](case-study-evalgate.md) is part of the public documentation. A separate
sanitized Northlift delivery-platform case study is maintained outside this
public repository as a private draft pending separate publication approval.
