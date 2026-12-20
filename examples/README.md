# Examples

This directory is packaged as `evalgate-examples-0.1.8.tgz` in the public
release. It contains:

- **Manifests** under `accepted/`, `rejected/` and `inconclusive/` for the
  allowlisted candidate fixtures and their policy expectations.
- **Policy files** under `policies/` are the exact policy digests used for the
  demonstration. `default-policy.json` sets `maximumDurationSeconds` to 30;
  `timeout-policy.json` sets it to 3 seconds.

The Kubernetes manifests intentionally omit `metadata.namespace`; apply them
with `kubectl -n evalgate-system apply -f ...`.

Checked-in evidence exports are intentionally not shipped: execution evidence
must come from the fresh evaluation just run in the trusted cluster and is
bound to an immutable worker image digest derived from the release archive.
Export it from the Kubernetes API and pass the published `release-manifest.json`:

```sh
kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system get agentevaluation \
  demo-known-good -o json > demo-known-good.json
./evalgate-gate-linux-amd64 verify \
  --evaluation demo-known-good.json \
  --candidate known-good \
  --policy-file examples/policies/default-policy.json \
  --release-manifest release-manifest.json
```

The gate re-validates the digest, request/status/evidence identity, suite and
policy bindings, observed image identity against the release manifest and the
independently recomputed decision. Obtain promotion inputs from the
authenticated Kubernetes API or an equivalent trusted channel; the digest is
an integrity checksum, not a file signature. See
[docs/security.md](../docs/security.md).

Machine-readable evidence for published acceptance runs is attached to the
release assets: the CI E2E execution exports (`accepted-known-good.json`,
`rejected-behavioral-regression.json`,
`inconclusive-missing-evidence.json`) and the clean-cluster verification
archive `release-verification-exports.tgz`. `missing-evidence`,
`worker-crash`, `unsupported candidate` and `wrong suite digest` intentionally
produce no stored evidence, so only their manifests and expected statuses are
shown.
