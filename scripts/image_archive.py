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

        # (manifest digest, config digest, nested OCI index digests)
        image_manifests: list[tuple[str, str, list[str]]] = []

        def walk(descriptor: dict[str, Any], nested_indexes: list[str]) -> None:
            digest = descriptor.get("digest", "")
            annotations = descriptor.get("annotations") or {}
            platform = descriptor.get("platform") or {}
            if annotations.get("vnd.docker.reference.type") == "attestation-manifest":
                return
            if platform.get("os") == "unknown" or platform.get("architecture") == "unknown":
                return
            obj = _blob(archive, descriptor)
            if "manifests" in obj and "config" not in obj:
                next_indexes = nested_indexes + [digest]
                for child in obj.get("manifests", []):
                    walk(child, next_indexes)
                return
            config = obj.get("config")
            if isinstance(config, dict) and isinstance(config.get("digest"), str):
                image_manifests.append((digest, config["digest"], nested_indexes))

        for descriptor in descriptors:
            walk(descriptor, [])

    # A containerd-backed Docker may report the manifest or index digest as
    # `docker image inspect .Id`, while the saved manifest records the config
    # digest. The runtime-reported identity must match a descriptor in this
    # archive; never resolve an unrelated archive by sole-manifest fallback.
    candidates = [
        item for item in image_manifests
        if image_id in (item[1], item[0]) or image_id in item[2]
    ]
    if not candidates:
        raise ValueError(f"{archive_path}: Docker-reported image ID {image_id} matches no archive descriptor")
    unique: dict[tuple[str, str], list[str]] = {}
    for manifest_digest, config_digest, nested in candidates:
        key = (manifest_digest, config_digest)
        unique.setdefault(key, [])
        for digest in nested:
            if digest not in unique[key]:
                unique[key].append(digest)
    if not unique:
        raise ValueError(f"{archive_path}: no OCI image manifest found")
    if len(unique) != 1:
        details = [(m, c) for m, c in unique]
        raise ValueError(
            f"{archive_path}: {len(unique)} candidate image manifests for {image_id}: {details}"
        )
    (manifest_digest, config_digest), nested_indexes = next(iter(unique.items()))
    result: dict[str, Any] = {
        "imageId": image_id,
        "manifestDigest": manifest_digest,
        "indexDigest": "sha256:" + hashlib.sha256(index_raw).hexdigest(),
    }
    if config_digest != image_id:
        result["configDigest"] = config_digest
    if nested_indexes:
        result["ociIndexDigests"] = sorted(nested_indexes)
    return result

if __name__ == "__main__":
    import sys

    if len(sys.argv) != 3:
        raise SystemExit("usage: image_archive.py ARCHIVE IMAGE_ID")
    print(json.dumps(inspect_saved_image(sys.argv[1], sys.argv[2])))
