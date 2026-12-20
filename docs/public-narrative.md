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
verification. v0.1.2 addresses those findings without changing fixtures or
thresholds and adds verification of downloaded public release assets from a
fresh cluster.

The scope is deliberately narrow: EvalGate evaluates trusted synthetic
fixtures, is not a hostile-code sandbox, does not provide cryptographic signing
or production HA, and its evidence checksum is an integrity binding rather than
proof of exporter authenticity. Its engineering value is the separation of
execution, verification and gating; explicit trust boundaries; fail-closed
recovery and evidence checks; exact tested-image provenance in release
packaging; ownership-checked disposable test environments; and a reproducible
public CI and release-verification path. A sanitized engineering case study is
available in [docs/case-study-northlift.md](case-study-northlift.md); external
publication of that case study requires separate approval.
