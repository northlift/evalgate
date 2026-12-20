#!/usr/bin/env python3
"""Resolve immutable identities from a docker-save image archive.

Docker's classic image store writes index.json directly to the image manifest,
while the containerd image store may write an OCI image index blob first.
Both forms resolve to the same config/manifest digests and are accepted.
"""

from __future__ import annotations

import hashlib
import json
import tarfile
from pathlib import Path
from typing import Any


def _blob(archive: tarfile.TarFile, descriptor: dict[str, Any]) -> dict[str, Any]:
    digest = descriptor.get("digest", "")
    if not digest.startswith("sha256:") or len(digest) != 71:
        raise ValueError(f"invalid OCI descriptor digest {digest!r}")
    member = archive.extractfile("blobs/sha256/" + digest.split(":", 1)[1])
    if member is None:
        raise ValueError(f"archive missing blob {digest}")
    return json.loads(member.read())


def inspect_saved_image(archive_path: Path | str, image_id: str) -> dict[str, Any]:
    """Return archive-derived identities for the image with config ``image_id``."""
    archive_path = Path(archive_path)
    with tarfile.open(archive_path, "r:*") as archive:
        index_member = archive.extractfile("index.json")
        if index_member is None:
            raise ValueError(f"{archive_path}: missing index.json")
        index_raw = index_member.read()
        descriptors = json.loads(index_raw).get("manifests", [])
        if not descriptors:
            raise ValueError(f"{archive_path}: no image descriptors in index.json")

        matches: list[tuple[str, list[str]]] = []

        def walk(descriptor: dict[str, Any], nested_indexes: list[str]) -> None:
            digest = descriptor.get("digest", "")
            obj = _blob(archive, descriptor)
            if "manifests" in obj and "config" not in obj:
                next_indexes = nested_indexes + [digest]
                for child in obj.get("manifests", []):
                    walk(child, next_indexes)
                return
            config = obj.get("config")
            if isinstance(config, dict) and config.get("digest") == image_id:
                matches.append((digest, nested_indexes))

        for descriptor in descriptors:
            walk(descriptor, [])

    unique: dict[str, list[str]] = {}
    for manifest_digest, nested in matches:
        unique.setdefault(manifest_digest, [])
        for digest in nested:
            if digest not in unique[manifest_digest]:
                unique[manifest_digest].append(digest)
    if not unique:
        raise ValueError(f"{archive_path}: no image manifest has config digest {image_id}")
    if len(unique) != 1:
        raise ValueError(f"{archive_path}: multiple manifests match config digest {image_id}")
    manifest_digest, nested_indexes = next(iter(unique.items()))
    result: dict[str, Any] = {
        "imageId": image_id,
        "manifestDigest": manifest_digest,
        "indexDigest": "sha256:" + hashlib.sha256(index_raw).hexdigest(),
    }
    if nested_indexes:
        result["ociIndexDigests"] = sorted(nested_indexes)
    return result


if __name__ == "__main__":
    import sys

    if len(sys.argv) != 3:
        raise SystemExit("usage: image_archive.py ARCHIVE IMAGE_ID")
    print(json.dumps(inspect_saved_image(sys.argv[1], sys.argv[2])))
