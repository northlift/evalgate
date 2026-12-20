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

The public record includes both releases and internal read-only conformance reviews.
v0.1.0 was withdrawn after a PARTIAL audit. v0.1.1 materially repaired the
first findings, but a fresh conformance review also returned PARTIAL, identifying residual
gaps in strict evidence validation, recovery durability, disposable-environment
safeguards, final-artifact hygiene, release-manifest binding, controlled
restoration testing, documentation consistency and post-publication
verification. v0.1.2 addressed those findings and added verification of
downloaded public release assets from a fresh cluster. A subsequent internal read-only
conformance review of v0.1.2 returned PARTIAL with no P0/P1 functional blockers but found
residual P2 issues in scanner coverage, verification-failure status persistence,
documentation references and the boundary of the separate case-study draft.
v0.1.3 closed those findings without changing fixtures or thresholds; a
follow-up review caught a README asset-list omission that was corrected before
the final v0.1.3 publication. Internal read-only conformance reviews of v0.1.3 through v0.1.7 returned
PARTIAL with bounded qualification findings. v0.1.4 made optimized-Python
execution fail closed, made public cleanup prove recorded cluster identity, and
removed stale local receipts. v0.1.5 made cleanup discovery failures terminate
without deleting ownership and made initial README downloads strict. v0.1.6
made cluster creation/cleanup discovery fail closed and anchored kubeconfig
paths to the physical project root so symlinks cannot escape, with negative
tests. v0.1.7 required and validated explicit DOCKER_HOST before the first Kind
call, cleared DOCKER_CONTEXT, recorded Docker host with cluster identity and
required the same endpoint in cleanup. The subsequent internal read-only conformance review of
v0.1.7 confirmed T01–T20 and ten gates PASS and found two remaining ambient
runtime selectors: KIND_EXPERIMENTAL_PROVIDER could choose a non-Docker Kind
provider, and standalone README cleanup did not repeat Helm API/credential
override sanitization. v0.1.8 rejects non-Docker providers and explicitly
selects the Docker provider in both README blocks and shared lib.sh, repeats
Helm override clearing in standalone cleanup, and adds extracted-README
negative tests for conflicting provider and Helm overrides. All acceptance
criteria remain unchanged without changing fixtures or thresholds. An internal
read-only conformance check of immutable v0.1.8 found no remaining
release-blocking defects. The publicly verifiable evidence is hosted tag CI run
[50622156309](https://github.com/northlift/evalgate/actions/runs/50622156309)
and the published `release-verification.json` and
`post-publication-verification.json` release assets; this is not a third-party
security certification.

The scope is deliberately narrow: EvalGate evaluates trusted synthetic
fixtures, is not a hostile-code sandbox, does not provide cryptographic signing
or production HA, and its evidence checksum is an integrity binding rather than
proof of exporter authenticity. Its engineering value is the separation of
execution, verification and gating; explicit trust boundaries; fail-closed
recovery and evidence checks; exact tested-image provenance in release
packaging; ownership-checked disposable test environments; and a reproducible
public CI and release-verification path. An [EvalGate audit and repair case
study](case-study-evalgate.md) is part of the public documentation. A separate
sanitized Northlift delivery-platform case study is published outside this
public repository at
[northlift/delivery-platform-case-study](https://github.com/northlift/delivery-platform-case-study).
