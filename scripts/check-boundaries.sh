#!/usr/bin/env bash
# Public repository hygiene gate: inspect the working tree and every reachable
# public Git blob for private infrastructure identifiers, credentials and local
# state. Findings print only rule names and paths, never matching content.
set -euo pipefail

if ! python3 - <<'PY_GUARD'
import sys
if sys.flags.optimize or not __debug__:
    raise SystemExit(1)
PY_GUARD
then
  echo "refusing optimized Python execution; unset PYTHONOPTIMIZE and do not pass -O" >&2
  exit 2
fi
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
python3 - <<'PY'
import re
import subprocess
import sys
from pathlib import Path

PATTERNS = {
    "user-home-path": re.compile(rb"/(?:home|Users)/[A-Za-z0-9_.-]+"),
    "private-ipv4": re.compile(
        rb"(?<![0-9])(?:10\.\d{1,3}\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|172\.(?:1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3})(?![0-9])"
    ),
    "private-key": re.compile(rb"-----BEGIN (?:OPENSSH |RSA |EC |DSA )?PRIVATE KEY-----"),
    "credential-assignment": re.compile(
        rb"(?i)(?:password|passwd|secret|api[_-]?key|access[_-]?token)\s*[:=]\s*['\"]?[A-Za-z0-9_./+=-]{12,}"
    ),
    "github-token": re.compile(rb"\b(?:ghp|gho|ghu|ghs|github_pat)_[A-Za-z0-9_]{20,}"),
    "cloud-access-key": re.compile(rb"\bAKIA[0-9A-Z]{16}\b"),
}
FORBIDDEN_PATHS = re.compile(r"(^|/)(?:\.env(?:\.|$)|.*\.(?:pem|key|p12)|kubeconfig[^/]*|.*\.kubeconfig)$")
SKIP_PREFIXES = (".local/", "dist/", ".terraform/")
MAX_BLOB = 4 * 1024 * 1024


def scan(label: str, data: bytes, findings: set[tuple[str, str]]) -> None:
    if len(data) > MAX_BLOB:
        findings.add((label, "oversized-public-file"))
        return
    for rule, pattern in PATTERNS.items():
        if pattern.search(data):
            findings.add((label, rule))


findings: set[tuple[str, str]] = set()
paths: set[str] = set()

# Working tree inventory: tracked and untracked, non-ignored public paths.
tracked = subprocess.run(
    ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
    check=True, capture_output=True,
).stdout.split(b"\0")
for raw in tracked:
    if not raw:
        continue
    rel = raw.decode("utf-8", "surrogateescape")
    if rel.startswith(SKIP_PREFIXES):
        findings.add((rel, "tracked-local-state"))
        continue
    paths.add(rel)
    path = Path(rel)
    if path.is_symlink():
        findings.add((rel, "symlink-in-public-tree"))
        continue
    if not path.is_file():
        continue
    if FORBIDDEN_PATHS.search(rel):
        findings.add((rel, "forbidden-secret-filename"))
    scan(rel, path.read_bytes(), findings)

# Reachable history inventory: scan every unique blob, not only HEAD files.
history = subprocess.run(
    ["git", "rev-list", "--objects", "--all"], check=True, capture_output=True
).stdout.splitlines()
seen_blobs: set[str] = set()
blob_paths: dict[str, str] = {}
for line in history:
    parts = line.split(maxsplit=1)
    if not parts:
        continue
    oid = parts[0].decode()
    label = parts[1].decode("utf-8", "replace") if len(parts) > 1 else oid
    if not label:
        continue
    if label.startswith(SKIP_PREFIXES):
        findings.add((f"history:{label}", "tracked-local-state"))
        continue
    blob_paths.setdefault(oid, label)
if blob_paths:
    proc = subprocess.Popen(
        ["git", "cat-file", "--batch"], stdin=subprocess.PIPE, stdout=subprocess.PIPE
    )
    assert proc.stdin and proc.stdout
    for oid, label in blob_paths.items():
        proc.stdin.write((oid + "\n").encode())
        proc.stdin.flush()
        header = proc.stdout.readline().decode().rstrip("\n")
        fields = header.split()
        if len(fields) < 3:
            continue
        kind = fields[1]
        size = int(fields[2])
        data = proc.stdout.read(size)
        proc.stdout.read(1)  # trailing newline
        if kind != "blob":
            continue
        seen_blobs.add(oid)
        if FORBIDDEN_PATHS.search(label):
            findings.add((f"history:{label}", "forbidden-secret-filename"))
        scan(f"history:{label}", data, findings)
    proc.stdin.close()
    if proc.wait() != 0:
        findings.add(("git history scan", "git-cat-file-failed"))

if findings:
    for label, rule in sorted(findings)[:30]:
        print(f"public boundary violation [{rule}]: {label}", file=sys.stderr)
    print(f"public boundary check failed: {len(findings)} issue(s)", file=sys.stderr)
    raise SystemExit(1)
print(
    f"public boundary check passed: {len(paths)} working-tree paths and "
    f"{len(seen_blobs)} unique reachable Git blobs inspected"
)
PY
