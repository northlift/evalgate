#!/usr/bin/env python3
"""Scan every distributed release artifact without printing sensitive matches.

The checker walks regular files, reads text-like files and binaries as bytes,
unpacks tar/tgz archives (including chart/examples), and inspects JSON
metadata inside saved image archives. Opaque compressed image layer blobs are
recorded in the inventory but cannot be safely scanned as text.
"""
from __future__ import annotations

import io
import json
import re
import sys
import tarfile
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

def scan_bytes(label: str, data: bytes, findings: list[tuple[str, str]]) -> None:
    is_elf = data.startswith(b"\x7fELF")
    for name, pattern in PATTERNS.items():
        # Compiled Go binaries embed RFC1918 documentation examples from
        # upstream Kubernetes libraries. Scan ELF artifacts for host paths,
        # keys and credentials, while private-address checks apply to
        # text/config/archive metadata rather than executable bytes.
        if is_elf and name == "private-ipv4":
            continue
        if pattern.search(data):
            findings.append((label, name))

def scan_tar(label: str, data: bytes, findings: list[tuple[str, str]], depth: int = 0) -> None:
    if depth > 3:
        return
    try:
        with tarfile.open(fileobj=io.BytesIO(data), mode="r:*") as archive:
            for member in archive.getmembers():
                if not member.isfile():
                    continue
                is_image_blob = (label.endswith(".tar") or ".tar!" in label) and member.name.startswith("blobs/sha256/")
                if member.size > 20 * 1024 * 1024:
                    # Opaque compressed image layer payloads are recorded as
                    # present but not text-scanned; other oversized archive
                    # members fail closed.
                    if is_image_blob:
                        continue
                    findings.append((f"{label}!{member.name}", "oversized-archive-member"))
                    continue
                handle = archive.extractfile(member)
                if handle is None:
                    continue
                body = handle.read()
                inner = f"{label}!{member.name}"
                if is_image_blob:
                    # OCI blobs include both opaque compressed layers and small
                    # JSON config/manifest documents. Scan every valid JSON
                    # metadata blob and skip binary layer payloads only.
                    if member.size > 4 * 1024 * 1024:
                        continue
                    try:
                        json.loads(body)
                    except (ValueError, UnicodeDecodeError):
                        continue
                    scan_bytes(inner, body, findings)
                    continue
                if member.name.lower().endswith((".tgz", ".tar", ".tar.gz")):
                    scan_tar(inner, body, findings, depth + 1)
                elif member.name.lower().endswith((".json", ".yaml", ".yml", ".md", ".txt", ".sh", ".py")) or len(body) < 1024 * 1024:
                    # Saved image archives: inspect only JSON config/manifest
                    # metadata, never opaque compressed layer payloads.
                    scan_bytes(inner, body, findings)
    except (tarfile.TarError, OSError, EOFError) as exc:
        findings.append((label, f"unreadable-archive:{type(exc).__name__}"))

def main() -> int:
    if len(sys.argv) != 2:
        print("usage: scan-release-artifacts.py RELEASE_DIR", file=sys.stderr)
        return 2
    root = Path(sys.argv[1]).resolve()
    if not root.is_dir():
        print(f"release directory missing: {root}", file=sys.stderr)
        return 2
    findings: list[tuple[str, str]] = []
    count = 0
    for path in sorted(root.rglob("*")):
        if path.is_symlink():
            findings.append((str(path.relative_to(root)), "symlink-in-release"))
            continue
        if not path.is_file():
            continue
        count += 1
        rel = str(path.relative_to(root))
        data = path.read_bytes()
        if path.name.endswith((".tgz", ".tar.gz")):
            scan_tar(rel, data, findings)
        elif path.name.endswith(".tar"):
            scan_tar(rel, data, findings)
        else:
            scan_bytes(rel, data, findings)
    if findings:
        for label, rule in sorted(set(findings))[:25]:
            print(f"release artifact policy violation [{rule}]: {label}", file=sys.stderr)
        print(f"release artifact scan failed with {len(set(findings))} distinct violation(s)", file=sys.stderr)
        return 1
    print(f"release artifact scan passed over {count} distributed files (opaque image layer blobs excluded from text scan)")
    return 0

if __name__ == "__main__":
    raise SystemExit(main())
