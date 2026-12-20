"""Negative and confirmed-removal behavior for disposable-cluster cleanup."""

from __future__ import annotations

import os
import shutil
import stat
import subprocess
from pathlib import Path


def _fixture(tmp_path: Path, kind_body: str) -> tuple[Path, Path, Path, Path]:
    root = tmp_path / "project"
    scripts = root / "scripts"
    scripts.mkdir(parents=True)
    source = Path(__file__).resolve().parents[2] / "scripts"
    shutil.copy2(source / "kind-down.sh", scripts / "kind-down.sh")
    shutil.copy2(source / "lib.sh", scripts / "lib.sh")
    fake_bin = tmp_path / "bin"
    fake_bin.mkdir()
    kind = fake_bin / "kind"
    kind.write_text("#!/usr/bin/env bash\n" + kind_body, encoding="utf-8")
    kind.chmod(kind.stat().st_mode | stat.S_IXUSR)
    local = root / ".local"
    local.mkdir()
    kubeconfig = local / "kubeconfig-evalgate"
    ownership = local / "kind-ownership" / "evalgate-e2e"
    ownership.parent.mkdir()
    kubeconfig.write_text("fixture kubeconfig\n", encoding="utf-8")
    ownership.write_text("kind-evalgate-e2e\nfixture-uid\n", encoding="utf-8")
    return root, kubeconfig, ownership, fake_bin


def _env(root: Path, fake_bin: Path) -> dict[str, str]:
    return {
        **os.environ,
        "PATH": f"{fake_bin}:{os.environ['PATH']}",
        "DOCKER_HOST": f"unix://{root}/.local/docker/docker.sock",
        "KUBECONFIG": str(root / ".local" / "kubeconfig-evalgate"),
    }


def test_discovery_failure_preserves_ownership_records(tmp_path: Path) -> None:
    root, kubeconfig, ownership, fake_bin = _fixture(
        tmp_path,
        'echo "docker unavailable" >&2\nexit 1\n',
    )
    proc = subprocess.run(
        ["bash", str(root / "scripts" / "kind-down.sh")],
        capture_output=True,
        text=True,
        env=_env(root, fake_bin),
        timeout=10,
    )
    assert proc.returncode != 0
    assert kubeconfig.is_file()
    assert ownership.is_file()


def test_confirmed_absence_removes_stale_records(tmp_path: Path) -> None:
    root, kubeconfig, ownership, fake_bin = _fixture(tmp_path, "exit 0\n")
    proc = subprocess.run(
        ["bash", str(root / "scripts" / "kind-down.sh")],
        capture_output=True,
        text=True,
        env=_env(root, fake_bin),
        timeout=10,
    )
    assert proc.returncode == 0, proc.stderr
    assert not kubeconfig.exists()
    assert not ownership.exists()


def test_kind_up_discovery_failure_blocks_creation(tmp_path: Path) -> None:
    root = tmp_path / "project"
    scripts = root / "scripts"
    scripts.mkdir(parents=True)
    source = Path(__file__).resolve().parents[2] / "scripts"
    shutil.copy2(source / "kind-up.sh", scripts / "kind-up.sh")
    shutil.copy2(source / "lib.sh", scripts / "lib.sh")
    fake_bin = tmp_path / "bin"
    fake_bin.mkdir()
    kind = fake_bin / "kind"
    kind.write_text('#!/usr/bin/env bash\necho "docker unavailable" >&2\nexit 1\n', encoding="utf-8")
    kind.chmod(kind.stat().st_mode | stat.S_IXUSR)
    local = root / ".local"
    local.mkdir()
    kubeconfig = local / "kubeconfig-evalgate"
    proc = subprocess.run(
        ["bash", str(scripts / "kind-up.sh")],
        capture_output=True,
        text=True,
        env=_env(root, fake_bin),
        timeout=10,
    )
    assert proc.returncode != 0
    assert "docker unavailable" in proc.stderr
    assert not kubeconfig.exists()
    assert not (local / "kind-ownership").exists()


def test_symlinked_default_kubeconfig_escape_is_rejected(tmp_path: Path) -> None:
    root, kubeconfig, ownership, fake_bin = _fixture(tmp_path, "exit 0\n")
    outside = tmp_path / "outside-kubeconfig"
    outside.write_text("outside\n", encoding="utf-8")
    kubeconfig.unlink()
    kubeconfig.symlink_to(outside)
    proc = subprocess.run(
        ["bash", str(root / "scripts" / "kind-down.sh")],
        capture_output=True,
        text=True,
        env=_env(root, fake_bin),
        timeout=10,
    )
    assert proc.returncode != 0
    assert "refusing symlinked default kubeconfig" in proc.stderr
    assert outside.read_text(encoding="utf-8") == "outside\n"
    assert ownership.is_file()


def test_symlinked_kind_kubeconfig_dir_escape_is_rejected(tmp_path: Path) -> None:
    root, _kubeconfig, ownership, _fake_bin = _fixture(tmp_path, "exit 0\n")
    (root / ".local" / "kubeconfig-evalgate").unlink()
    outside_dir = tmp_path / "outside-kind"
    outside_dir.mkdir()
    (outside_dir / "kubeconfig-escape").write_text("outside\n", encoding="utf-8")
    (root / ".local" / "kind-kubeconfigs").symlink_to(outside_dir)
    fake_bin = tmp_path / "bin"
    proc = subprocess.run(
        ["bash", str(root / "scripts" / "kind-down.sh")],
        capture_output=True,
        text=True,
        env={
            **_env(root, fake_bin),
            "KUBECONFIG": str(root / ".local" / "kind-kubeconfigs" / "kubeconfig-escape"),
        },
        timeout=10,
    )
    assert proc.returncode != 0
    assert "refusing symlinked kind kubeconfig directory" in proc.stderr
    assert ownership.is_file()
