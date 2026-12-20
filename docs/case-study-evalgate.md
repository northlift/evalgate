# EvalGate audit and repair case study

> Public project case study. It uses no internal hostnames, addresses, domains,
> repository identifiers, credentials, private receipts, agent conversations or
> raw logs. The separate sanitized Northlift delivery-platform case study is
> published outside this public repository at
> [northlift/delivery-platform-case-study](https://github.com/northlift/delivery-platform-case-study).

## Context and engineering problem

Northlift's infrastructure work exposed a recurring release-verification
problem: an automated change could report success while its supporting evidence
was incomplete, produced by a different artifact revision, or weakened by the
same component under test. A release process needs an independent boundary that
answers a narrower question than "did the agent say it passed?": *did the exact
candidate perform the required behavior against the immutable suite and policy,
and is the stored evidence complete, associated and reproducible?*

The platform brief set constraints that shaped the design more than feature
breadth: no GPU, paid inference endpoint, cloud account or external credential
for the default demonstration; deterministic synthetic fixtures; a
Kubernetes-native controller; and explicit fail-closed behavior. The resulting
project, EvalGate, is an open-source reference implementation. It deliberately
evaluates trusted allowlisted fixtures rather than pretending to sandbox
arbitrary hostile agents.

## Abstract architecture

EvalGate separates three responsibilities:

1. **Execution worker.** A restricted Python worker runs deterministic mock
   tools and emits raw observations—tool calls, arguments, outcomes and final
   synthetic state—to a bounded termination message. It emits no verdict.
2. **Controller and independent verifier.** A Go controller turns an
   `AgentEvaluation` request into a bounded, non-root, read-only Kubernetes Job;
   records deterministic execution identity; reads the worker observations;
   independently replays behavioral verification; and applies policy to store a
   terminal decision and evidence envelope. Missing, malformed, truncated,
   mismatched or timed-out evidence fails closed.
3. **Release gate.** A standalone Go CLI re-validates an exported evaluation
   against the canonical suite, policy and published release manifest, binding
   request, evidence, Job identity, attempt/deadline bounds and immutable image
   identities. It prints promotion or denial. Its digest is an integrity
   checksum, not a cryptographic signature, so inputs must come from an
   authenticated fresh API/CI channel.

The trust boundaries are intentionally explicit: the worker's process is
restricted by Kubernetes controls, but trusted fixture code is not treated as a
hostile-code sandbox; NetworkPolicy effectiveness depends on the CNI; release
verification checks running image identities separately from individual
execution exports; and standalone replay of a genuine old export for the same
immutable target requires external freshness control.

## What the audits changed

The first public release had a working controller but failed an independent
conformance re-audit. The useful lesson was not merely the list of defects; it
was how often each defect crossed a boundary the design claimed to enforce:

- **Evidence integrity was not the same as evidence completeness.** Typed JSON
  decoding silently ignored unknown fields and could not distinguish zero from
  omitted values. The repair added strict decoding (duplicate keys, unknown
  fields, trailing data and required-field presence), full scenario/action/
  final-state validation, unconditional policy default resolution, Job UID
  binding in evidence, attempt/retry-budget bounds and lifecycle deadline
  checks. Malformed partial observations now invalidate evidence instead of
  being counted as ordinary scenario failures.
- **A checksum does not authenticate the exporter.** Documentation and the
  gate contract now state exactly what is proved and what is not. A consumer
  must supply fresh output from an authenticated source; the gate verifies
  consistency and content identity rather than origin.
- **Recovery needed durable intent, not optimistic cleanup.** The controller
  now records deterministic execution intent before creating the Job and fails
  closed when intent or a recorded Job disappears. It refuses to adopt a Job
  whose UID changed, uses UID delete preconditions, and bounds both Job and
  whole-lifecycle deadlines from creation time. Unit tests inject Delete
  failures during retry and cancellation to show the attempt is persisted
  before cleanup and cancellation cannot finalize early.
- **Disposable test infrastructure needs ownership proof.** A scheduler is not
  a safety boundary for destructive tests. Scripts now require an explicit
  project rootless Docker endpoint (with a narrowly restricted hosted-CI
  exception), canonical project-scoped kubeconfig paths, a live cluster
  identity matching an ownership marker, and teardown failure propagation.
  Existing unmarked clusters are never adopted by writing a marker for them.
- **Evidence must bind to distributed artifacts.** CI packages the exact
  acceptance-tested images rather than rebuilding them, resolves OCI archive
  identity variants without fallback to an unrelated sole manifest, validates
  revision/chart/manager/worker inventory in the release manifest, and adds a
  post-publication job that downloads public assets and re-verifies them on a
  fresh disposable cluster.
- **Controlled recovery tests need material change.** In the acceptance suite,
  three development chart revisions now differ materially: a retained-evidence
  baseline, a defective revision with no running controller where a new request
  remains pending without creating a Job, and a restored revision that recovers
  the pending request. Retained records are re-exported from the API after
  restoration before gate verification, rather than replaying an old file.
- **Hygiene checks must fail closed and cover distribution.** The public
  boundary scanner now propagates scan errors, inspects reachable Git blobs as
  well as the working tree, and never prints matching content. A separate
  final-artifact scanner inspects distributed files, archive members and image
  metadata, reporting rule/path only. Opaque compressed image layer blobs are
  documented as an excluded text-scan boundary rather than implicitly claimed.

## Operational lessons

1. **Separate reporting from deciding.** Keeping the worker verdict-free made
   independent verification and tamper tests concrete.
2. **Freeze acceptance before repairing.** Repairs preserved fixtures,
   thresholds and test intent; new checks tightened evidence integrity rather
   than adjusting scores to pass.
3. **Exercise the failure boundaries, not only the happy path.** Delete
   failures, missing Jobs, replacement UIDs, queued deadlines, malformed JSON,
   foreign labeled resources and teardown failures found defects that a normal
   end-to-end success could not expose.
4. **State measurement limits beside numbers.** Five repeated trials, a single
   whole-node container snapshot, preloaded images and terminal-status timing
   are useful observations only with those scope labels attached.
5. **Documentation is part of the release contract.** `spec.cancel` versus a
   stale path, a chart version, a trust caveat or a test claim that outlives its
   evidence can mislead an operator even when the binary behaves correctly.

## Outcome and limits

The project demonstrates a small Kubernetes controller, independent behavioral
verification, bounded failure handling, reproducible container-artifact
binding, disposable-environment safeguards and a public release/verification
pipeline built without paid inference or cloud dependencies. It does not claim
production HA, hostile-code isolation, cryptographic signing, cloud
Infrastructure-as-Code application or universal agent evaluation. Later
audits and corrections are part of the case study because the boundary between
"works in a demo" and "has evidence a skeptical operator can inspect" is the
actual engineering result.
