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
