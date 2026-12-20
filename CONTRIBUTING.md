# Contributing

EvalGate is an independent public project. Contributions must keep it free of
private infrastructure, credentials and paid dependencies, and must not weaken
the frozen behavioral acceptance criteria or evidence checks.

## Development setup

Tested toolchain (2026-12-19): Go 1.27.5, Python 3.12.12 with pytest 9.2.0,
Helm v4.3.0, OpenTofu v1.13.11 (Terraform 1.8+ compatible), controller-gen
v0.23.0, Kind v0.33.0, kubectl v1.37.4, Docker and GNU make. CI installs pinned
CLI tools with `scripts/ci-install-tools.sh` and verifies SHA-256 digests.

Run the non-cluster checks locally:

```sh
make ci
go test -race ./...
```

Run the disposable Kind acceptance suite (it deletes/recreates its own
`evalgate-e2e` cluster and writes `.local/e2e-artifacts/e2e-summary.json`):

```sh
make e2e
make kind-down
```

Scripts refuse ambient kubeconfigs outside project-confined paths and
non-project Docker endpoints. The CI-only exception requires
`EVALGATE_ALLOW_EXTERNAL_DOCKER=1`, `GITHUB_ACTIONS=true`, `CI=true`, and
`DOCKER_HOST=unix:///var/run/docker.sock`; it is not a local override. Never
reuse an unrelated lab daemon or point tests at a production context.

## Pull requests

- Keep changes focused; do not commit `.local/`, `dist/`, state files, evidence
  exports containing private data, or generated caches.
- `make ci` must pass. Changes to controller, verifier, policy, evidence or
  chart behavior must keep all T01-T20 E2E checks passing and add unit coverage
  where applicable.
- Do not modify T01-T20 acceptance semantics, policy defaults/precedence,
  evidence size limits, restricted pod security or RBAC least privilege without
  a reviewed design change described in the PR.
- Run the boundary check before submitting; never include credentials, tokens,
  private hostnames or workstation-specific paths in source, docs, evidence or
  logs.
- Update documentation and the example manifests/evidence when public behavior
  or the install surface changes.

## Release process

Releases are `vX.Y.Z` tags. The public `ci` workflow on the exact tag revision
runs unit/static checks, Helm/Terraform validation, the full T01-T20 Kind
acceptance suite, packages checksummed artifacts, verifies those artifacts on
a fresh Kind cluster, and publishes the GitHub Release only after verification
passes. Release notes live in `docs/release-notes-vX.Y.Z.md`; the manifest
records the exact source revision and image digests.

## Reporting

Use GitHub issues for reproducible bugs and feature discussion; do not include
secrets. Report security concerns privately as described in
[SECURITY.md](SECURITY.md). By contributing you agree your contributions are
licensed under Apache-2.0.
