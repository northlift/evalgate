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


def _tools(tmp_path: Path, existing: bool = False) -> tuple[Path, Path]:
    bin_dir = tmp_path / "bin"
    bin_dir.mkdir(exist_ok=True)
    log = tmp_path / "calls.log"
    common = f'''#!/usr/bin/env bash
printf '%s|%s|%s|%s|%s\\n' "$(basename "$0")" "${{DOCKER_HOST:-unset}}" "${{DOCKER_CONTEXT-unset}}" "${{KIND_EXPERIMENTAL_PROVIDER-unset}}" "$*" >> '{log}'
'''
    docker = bin_dir / "docker"
    docker.write_text(common + "exit 0\n", encoding="utf-8")
    docker.chmod(docker.stat().st_mode | stat.S_IXUSR)
    kind = bin_dir / "kind"
    listing = "evalgate-demo" if existing else ""
    kind.write_text(
        common
        + f'''if [[ "${{1:-}}" == "get" && "${{2:-}}" == "clusters" ]]; then
  printf '{listing}\\n'
  exit 0
fi
exit 0
''',
        encoding="utf-8",
    )
    kind.chmod(kind.stat().st_mode | stat.S_IXUSR)
    kubectl = bin_dir / "kubectl"
    kubectl.write_text(
        common
        + '''case "$*" in
  *"config current-context"*) echo kind-evalgate-demo ;;
  *"get namespace kube-system"*) printf fixture-uid ;;
  *"get nodes -o name"*) echo node/evalgate-demo-control-plane ;;
esac
exit 0
''',
        encoding="utf-8",
    )
    kubectl.chmod(kubectl.stat().st_mode | stat.S_IXUSR)
    helm = bin_dir / "helm"
    helm.write_text(
        common
        + f'''printf 'helm-env|%s|%s|%s\\n' "${{HELM_KUBEAPISERVER-unset}}" "${{HELM_KUBETOKEN-unset}}" "${{HELM_KUBECONTEXT-unset}}" >> '{log}'
exit 0
''',
        encoding="utf-8",
    )
    helm.chmod(helm.stat().st_mode | stat.S_IXUSR)
    return bin_dir, log


def _run(tmp_path: Path, block: str, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
    work = tmp_path / "work"
    work.mkdir(exist_ok=True)
    ownership = work / "evalgate-demo.ownership"
    src = tmp_path / "evalgate-demo.ownership"
    if src.is_file() and not ownership.exists():
        ownership.write_text(src.read_text(encoding="utf-8"), encoding="utf-8")
    return subprocess.run(
        ["bash"],
        input=block,
        text=True,
        capture_output=True,
        env=env,
        cwd=work,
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


def test_creation_clears_conflicting_context_and_selects_docker_provider(tmp_path: Path) -> None:
    bin_dir, log = _tools(tmp_path, existing=True)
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
    assert lines[0] == f"docker|{host}|unset|docker|info"
    assert lines[1] == f"kind|{host}|unset|docker|get clusters"
    assert not any("create cluster" in line for line in lines)


def test_creation_rejects_conflicting_kind_provider(tmp_path: Path) -> None:
    bin_dir, log = _tools(tmp_path)
    host = "unix:///tmp/intended-docker.sock"
    env = {
        **os.environ,
        "PATH": f"{bin_dir}:{os.environ['PATH']}",
        "DOCKER_HOST": host,
        "KIND_EXPERIMENTAL_PROVIDER": "podman",
    }
    proc = _run(tmp_path, _readme_block("Create a disposable cluster using"), env)
    assert proc.returncode != 0
    assert "refusing non-Docker KIND_EXPERIMENTAL_PROVIDER: podman" in proc.stderr
    assert not log.exists()


def test_cleanup_rejects_changed_docker_endpoint_before_kind_mutation(tmp_path: Path) -> None:
    bin_dir, log = _tools(tmp_path, existing=True)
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


def test_cleanup_rejects_conflicting_kind_provider(tmp_path: Path) -> None:
    bin_dir, log = _tools(tmp_path, existing=True)
    (tmp_path / "evalgate-demo.ownership").write_text(
        "unix:///tmp/recorded-docker.sock\nkind-evalgate-demo\nfixture-uid\n",
        encoding="utf-8",
    )
    env = {
        **os.environ,
        "PATH": f"{bin_dir}:{os.environ['PATH']}",
        "DOCKER_HOST": "unix:///tmp/recorded-docker.sock",
        "KIND_EXPERIMENTAL_PROVIDER": "nerdctl",
    }
    proc = _run(tmp_path, _readme_block("Clean up only after proving"), env)
    assert proc.returncode != 0
    assert "refusing non-Docker KIND_EXPERIMENTAL_PROVIDER: nerdctl" in proc.stderr
    assert not log.exists()


def test_cleanup_uses_docker_provider_and_clears_helm_overrides(tmp_path: Path) -> None:
    bin_dir, log = _tools(tmp_path, existing=True)
    (tmp_path / "evalgate-demo.ownership").write_text(
        "unix:///tmp/recorded-docker.sock\nkind-evalgate-demo\nfixture-uid\n",
        encoding="utf-8",
    )
    env = {
        **os.environ,
        "PATH": f"{bin_dir}:{os.environ['PATH']}",
        "DOCKER_HOST": "unix:///tmp/recorded-docker.sock",
        "DOCKER_CONTEXT": "ambient-wrong-context",
        "HELM_KUBEAPISERVER": "https://ambient.invalid",
        "HELM_KUBETOKEN": "secret",
        "HELM_KUBECONTEXT": "ambient-wrong-context",
        "HELM_NAMESPACE": "ambient-wrong-namespace",
    }
    proc = _run(tmp_path, _readme_block("Clean up only after proving"), env)
    assert proc.returncode == 0, proc.stderr
    text = log.read_text(encoding="utf-8")
    assert "ambient.invalid" not in text
    assert "secret" not in text
    assert "ambient-wrong" not in text
    assert "|docker|get clusters" in text
    assert "helm-env|unset|unset|unset" in text
    assert "helm-env" in text and "uninstall evalgate" in text
