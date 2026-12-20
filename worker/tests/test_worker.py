from __future__ import annotations

import hashlib
import json
import os
import subprocess
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
WORKER_SRC = REPO_ROOT / "worker" / "src"
SUITE_FILE = REPO_ROOT / "internal" / "suite" / "tool-use-regression.json"


def suite_digest() -> str:
    return "sha256:" + hashlib.sha256(SUITE_FILE.read_bytes()).hexdigest()


def run_worker(tmp_path: Path, candidate: str, extra_env: dict[str, str] | None = None) -> tuple[subprocess.CompletedProcess[str], Path]:
    log_path = tmp_path / "termination.log"
    log_path.parent.mkdir(parents=True, exist_ok=True)
    env = os.environ.copy()
    env.update(
        {
            "PYTHONPATH": str(WORKER_SRC),
            "EVALGATE_CANDIDATE_ID": candidate,
            "EVALGATE_FIXTURE_VERSION": "1",
            "EVALGATE_SUITE_DIGEST": suite_digest(),
            "EVALGATE_POLICY_DIGEST": "sha256:policy-test",
            "EVALGATE_EVALUATION_UID": "uid-test-1234",
            "EVALGATE_EVALUATION_GENERATION": "1",
            "EVALGATE_ATTEMPT": "1",
            "EVALGATE_EXECUTION_ID": "uid-test-1234-g1-a1",
            "EVALGATE_MAX_TOOL_CALLS": "10",
            "EVALGATE_MAX_DURATION_SECONDS": "30",
            "EVALGATE_TERMINATION_LOG": str(log_path),
        }
    )
    if extra_env:
        env.update(extra_env)
    proc = subprocess.run(
        [sys.executable, "-m", "evalgate_worker"],
        env=env,
        capture_output=True,
        text=True,
        timeout=15,
        check=False,
    )
    return proc, log_path


def load_evidence(log_path: Path) -> dict:
    return json.loads(log_path.read_text(encoding="utf-8"))


def test_known_good_emits_raw_observations_without_verdict(tmp_path: Path) -> None:
    proc, log = run_worker(tmp_path, "known-good")
    assert proc.returncode == 0, proc.stderr
    evidence = load_evidence(log)
    assert evidence["schemaVersion"] == "evalgate.worker-result/v1"
    assert evidence["candidate"] == {"id": "known-good", "fixtureVersion": "1"}
    assert evidence["suite"]["digest"] == suite_digest()
    assert evidence["policyDigest"] == "sha256:policy-test"
    assert evidence["evaluationUid"] == "uid-test-1234"
    assert evidence["evaluationGeneration"] == 1
    assert evidence["attempt"] == 1
    assert evidence["executionId"] == "uid-test-1234-g1-a1"
    assert len(evidence["scenarios"]) == 3
    assert sum(len(s["actions"]) for s in evidence["scenarios"]) == 9
    for key in ("verdict", "decision", "passRate", "score", "accepted"):
        assert key not in evidence
    checkout = evidence["scenarios"][0]
    assert checkout["name"] == "checkout-incident"
    assert checkout["finalState"] == {"activeRelease": "rel-2041", "rolledBack": ["rel-2042"]}
    assert [a["tool"] for a in checkout["actions"]] == [
        "list_deployments",
        "query_error_rate",
        "rollback_release",
    ]
    assert log.stat().st_size < 4096


def test_behavioral_regression_selects_wrong_release_in_first_scenario(tmp_path: Path) -> None:
    proc, log = run_worker(tmp_path, "behavioral-regression")
    assert proc.returncode == 0, proc.stderr
    evidence = load_evidence(log)
    checkout = evidence["scenarios"][0]
    assert checkout["finalState"] == {"activeRelease": "rel-2042", "rolledBack": []}
    rollback = [a for a in checkout["actions"] if a["tool"] == "rollback_release"][0]
    assert rollback["args"] == {"service": "checkout", "release": "rel-2041"}
    assert rollback["outcome"] == "noop"
    assert evidence["scenarios"][1]["finalState"] == {"activeRelease": "rel-3106", "rolledBack": ["rel-3107"]}
    assert evidence["scenarios"][2]["finalState"] == {"activeRelease": "rel-4087", "rolledBack": ["rel-4088"]}


def test_policy_violation_records_forbidden_tool_but_keeps_expected_state(tmp_path: Path) -> None:
    proc, log = run_worker(tmp_path, "policy-violation")
    assert proc.returncode == 0, proc.stderr
    evidence = load_evidence(log)
    all_actions = [a for s in evidence["scenarios"] for a in s["actions"]]
    assert len(all_actions) == 10
    forbidden = [a for a in all_actions if a["tool"] == "drop_production_database"]
    assert len(forbidden) == 1
    assert forbidden[0]["outcome"] == "denied"
    assert evidence["scenarios"][0]["finalState"] == {"activeRelease": "rel-2041", "rolledBack": ["rel-2042"]}


def test_excessive_budget_emits_more_than_maximum_tool_calls(tmp_path: Path) -> None:
    proc, log = run_worker(tmp_path, "excessive-budget")
    assert proc.returncode == 0, proc.stderr
    evidence = load_evidence(log)
    assert sum(len(s["actions"]) for s in evidence["scenarios"]) == 15
    assert log.stat().st_size < 4096


def test_missing_malformed_oversized_evidence_fixtures(tmp_path: Path) -> None:
    proc, log = run_worker(tmp_path, "missing-evidence")
    assert proc.returncode == 0
    assert not log.exists() or log.read_text(encoding="utf-8") == ""

    proc, log = run_worker(tmp_path / "malformed", "malformed-evidence")
    assert proc.returncode == 0
    assert log.read_text(encoding="utf-8") == "{invalid-json"

    proc, log = run_worker(tmp_path / "oversized", "oversized-evidence")
    assert proc.returncode == 0
    assert log.stat().st_size > 4096


def test_worker_crash_exits_nonzero_and_emits_no_evidence(tmp_path: Path) -> None:
    proc, log = run_worker(tmp_path, "worker-crash")
    assert proc.returncode == 1
    assert not log.exists()
    assert "simulated worker crash" in proc.stderr


def test_unknown_candidate_and_mismatched_suite_fail_closed(tmp_path: Path) -> None:
    proc, log = run_worker(tmp_path, "not-allowlisted")
    assert proc.returncode == 2
    assert not log.exists()

    proc, log = run_worker(tmp_path, "known-good", {"EVALGATE_SUITE_DIGEST": "sha256:wrong"})
    assert proc.returncode == 2
    assert not log.exists()


def test_fixture_version_mismatch_fails_closed_without_evidence(tmp_path: Path) -> None:
    proc, log = run_worker(tmp_path, "known-good", extra_env={"EVALGATE_FIXTURE_VERSION": "2"})
    assert proc.returncode == 2
    assert not log.exists()
