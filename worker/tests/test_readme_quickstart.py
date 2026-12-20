"""Run public README quickstart guards with fake Docker/Kind tools."""

from __future__ import annotations

import os
import stat
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def _readme_block(marker: str) -> str:
    text = (ROOT / "README.md").read_text(encoding="utf-8")
    start = text.index(marker)
    start = text.index("```bash\n", start) + len("```bash\n")
    end = text.index("```", start)
    return text[start:end]


def _tools(tmp_path: Path) -> tuple[Path, Path]:
    bin_dir = tmp_path / "bin"
    bin_dir.mkdir(exist_ok=True)
    log = tmp_path / "calls.log"
    common = f'''#!/usr/bin/env bash
printf '%s|%s|%s|%s\\n' "$(basename "$0")" "${{DOCKER_HOST:-unset}}" "${{DOCKER_CONTEXT-unset}}" "$*" >> '{log}'
'''
    docker = bin_dir / "docker"
    docker.write_text(common + 'exit 0\n', encoding="utf-8")
    docker.chmod(docker.stat().st_mode | stat.S_IXUSR)
    kind = bin_dir / "kind"
    kind.write_text(
        common
        + '''if [[ "${1:-}" == "get" && "${2:-}" == "clusters" ]]; then
  printf 'evalgate-demo\\n'
  exit 0
fi
exit 0
''',
        encoding="utf-8",
    )
    kind.chmod(kind.stat().st_mode | stat.S_IXUSR)
    return bin_dir, log


def _run(tmp_path: Path, block: str, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        ["bash"],
        input=block,
        text=True,
        capture_output=True,
        env=env,
        cwd=tmp_path,
        timeout=10,
    )


def test_creation_requires_explicit_docker_host(tmp_path: Path) -> None:
    bin_dir, log = _tools(tmp_path)
    env = {**os.environ, "PATH": f"{bin_dir}:{os.environ['PATH']}"}
    env.pop("DOCKER_HOST", None)
    proc = _run(tmp_path, _readme_block("Create a disposable cluster using"), env)
    assert proc.returncode != 0
    assert "set DOCKER_HOST explicitly" in proc.stderr
    assert not log.exists()


def test_creation_clears_conflicting_context_before_discovery(tmp_path: Path) -> None:
    bin_dir, log = _tools(tmp_path)
    host = "unix:///tmp/intended-docker.sock"
    env = {
        **os.environ,
        "PATH": f"{bin_dir}:{os.environ['PATH']}",
        "DOCKER_HOST": host,
        "DOCKER_CONTEXT": "ambient-wrong-context",
    }
    proc = _run(tmp_path, _readme_block("Create a disposable cluster using"), env)
    assert proc.returncode != 0
    assert "refusing to reuse existing Kind cluster" in proc.stderr
    lines = log.read_text(encoding="utf-8").splitlines()
    assert lines[0] == f"docker|{host}|unset|info"
    assert lines[1] == f"kind|{host}|unset|get clusters"
    assert not any("create cluster" in line for line in lines)


def test_cleanup_rejects_changed_docker_endpoint_before_kind_mutation(tmp_path: Path) -> None:
    bin_dir, log = _tools(tmp_path)
    (tmp_path / "evalgate-demo.ownership").write_text(
        "unix:///tmp/recorded-docker.sock\nkind-evalgate-demo\nfixture-uid\n",
        encoding="utf-8",
    )
    env = {
        **os.environ,
        "PATH": f"{bin_dir}:{os.environ['PATH']}",
        "DOCKER_HOST": "unix:///tmp/different-docker.sock",
        "DOCKER_CONTEXT": "ambient-wrong-context",
    }
    proc = _run(tmp_path, _readme_block("Clean up only after proving"), env)
    assert proc.returncode != 0
    assert not log.exists()
