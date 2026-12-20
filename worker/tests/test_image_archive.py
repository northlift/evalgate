import hashlib
import json
import sys
import tarfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
from image_archive import inspect_saved_image  # noqa: E402


def _blob(data: dict) -> tuple[str, bytes]:
    raw = json.dumps(data, sort_keys=True).encode()
    digest = "sha256:" + hashlib.sha256(raw).hexdigest()
    return digest, raw


def _write_archive(path: Path, nested: bool) -> str:
    config = {"architecture": "amd64", "os": "linux", "rootfs": {"type": "layers"}}
    config_digest, config_raw = _blob(config)
    manifest = {
        "schemaVersion": 2,
        "config": {"digest": config_digest, "size": len(config_raw)},
        "layers": [],
    }
    manifest_digest, manifest_raw = _blob(manifest)
    top: dict = {
        "mediaType": "application/vnd.oci.image.manifest.v1+json",
        "digest": manifest_digest,
        "size": len(manifest_raw),
        "platform": {"architecture": "amd64", "os": "linux"},
    }
    blobs = {config_digest: config_raw, manifest_digest: manifest_raw}
    if nested:
        attestation_config = {"architecture": "unknown", "os": "unknown"}
        attestation_config_digest, attestation_config_raw = _blob(attestation_config)
        attestation_manifest = {
            "schemaVersion": 2,
            "config": {"digest": attestation_config_digest, "size": len(attestation_config_raw)},
            "layers": [],
        }
        attestation_manifest_digest, attestation_manifest_raw = _blob(attestation_manifest)
        blobs[attestation_config_digest] = attestation_config_raw
        blobs[attestation_manifest_digest] = attestation_manifest_raw
        attestation = {
            "mediaType": "application/vnd.oci.image.manifest.v1+json",
            "digest": attestation_manifest_digest,
            "size": len(attestation_manifest_raw),
            "platform": {"architecture": "unknown", "os": "unknown"},
            "annotations": {
                "vnd.docker.reference.type": "attestation-manifest",
                "vnd.docker.reference.digest": manifest_digest,
            },
        }
        index = {
            "schemaVersion": 2,
            "mediaType": "application/vnd.oci.image.index.v1+json",
            "manifests": [top, attestation],
        }
        index_raw = json.dumps(index).encode()
        index_digest = "sha256:" + hashlib.sha256(index_raw).hexdigest()
        blobs[index_digest] = index_raw
        top = {"mediaType": index["mediaType"], "digest": index_digest, "size": len(index_raw)}
    with tarfile.open(path, "w") as archive:
        raw_index = json.dumps({"schemaVersion": 2, "manifests": [top]}).encode()
        for name, data in [("index.json", raw_index), *[(f"blobs/sha256/{d.split(':')[1]}", b) for d, b in blobs.items()]]:
            info = tarfile.TarInfo(name)
            info.size = len(data)
            import io

            archive.addfile(info, io.BytesIO(data))
    return config_digest


def test_classic_and_nested_oci_archives(tmp_path: Path) -> None:
    for nested in (False, True):
        archive = tmp_path / f"image-{nested}.tar"
        image_id = _write_archive(archive, nested)
        info = inspect_saved_image(archive, image_id)
        assert info["imageId"] == image_id
        assert info["manifestDigest"].startswith("sha256:")
        assert info["indexDigest"].startswith("sha256:")
        assert ("ociIndexDigests" in info) is nested
        assert "configDigest" not in info
        # Containerd-backed Docker may report the manifest or nested index as .Id.
        for runtime_id in (info["manifestDigest"], *info.get("ociIndexDigests", [])):
            alternate = inspect_saved_image(archive, runtime_id)
            assert alternate["configDigest"] == image_id
            assert alternate["imageId"] == runtime_id


def test_unmatched_runtime_identity_is_rejected(tmp_path: Path) -> None:
    archive = tmp_path / "image.tar"
    _write_archive(archive, True)
    try:
        inspect_saved_image(archive, "sha256:" + "0" * 64)
    except ValueError as exc:
        assert "matches no archive descriptor" in str(exc)
    else:
        raise AssertionError("unmatched Docker identity must not use a sole-manifest fallback")
