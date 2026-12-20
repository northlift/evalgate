# Security policy

## Supported versions

| Version | Supported |
|---|---|
| 0.1.x | Best-effort security fixes on the public repository |

EvalGate v0.1.0 is tested on Kubernetes v1.37.0 via Kind v0.33.0 (chart
advertises Kubernetes >=1.30.0). It is a release-verification controller for
trusted synthetic fixtures, not a hostile-code sandbox or multi-tenant service.
See [docs/security.md](docs/security.md) for the complete threat model,
controls and limitations.

## Reporting a vulnerability

Use GitHub private vulnerability reporting for this repository:
https://github.com/northlift/evalgate/security/advisories/new

Do not open a public issue with exploit details, secrets or credentials. Include
affected version, conditions, impact and a minimal reproduction if possible.
Maintainers will coordinate disclosure on a best-effort basis; there is no
commercial SLA.

## Security expectations

- Never commit credentials, tokens, private hostnames or cluster state.
- Run only on disposable/test infrastructure unless a separate deployment
  review has accepted the trust model.
- Do not add arbitrary candidate images or untrusted workload execution without
  a new threat model and independent review.
- Pin container base images by digest and CI actions/tools by commit or
  SHA-256; keep worker runtime dependencies empty unless reviewed.
