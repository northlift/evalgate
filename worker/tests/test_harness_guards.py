"""Fail closed if Python runs tests or scripts with assertions optimized away."""

from __future__ import annotations

import os
import subprocess
import sys
from pathlib import Path

if sys.flags.optimize or not __debug__:
    raise RuntimeError("tests require unoptimized Python; unset PYTHONOPTIMIZE and do not pass -O")


def test_e2e_rejects_optimized_python() -> None:
    root = Path(__file__).resolve().parents[2]
    proc = subprocess.run(
        [sys.executable, "-O", str(root / "scripts" / "e2e.py")],
        text=True,
        capture_output=True,
        env={**os.environ, "PYTHONOPTIMIZE": ""},
        timeout=10,
    )
    assert proc.returncode != 0
    assert "refusing optimized Python execution" in proc.stderr


def test_shell_harness_rejects_pythonoptimize() -> None:
    root = Path(__file__).resolve().parents[2]
    proc = subprocess.run(
        ["bash", str(root / "scripts" / "e2e.sh")],
        text=True,
        capture_output=True,
        env={**os.environ, "PYTHONOPTIMIZE": "1"},
        timeout=10,
    )
    assert proc.returncode != 0
    assert "refusing optimized Python execution" in proc.stderr
