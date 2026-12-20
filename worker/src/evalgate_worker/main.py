"""Deterministic synthetic agent fixtures and mock tool boundary.

The worker never computes or emits an authoritative pass/fail score. It executes
a deterministic synthetic candidate against a local mock tool interface and
writes raw observable actions and final synthetic state to its bounded
termination message. The Go controller independently verifies those observations
against the versioned suite and applies policy.
"""

from __future__ import annotations

import hashlib
import json
import os
import signal
import sys
import time
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from . import FIXTURE_VERSION


def suite_path() -> Path:
    override = os.environ.get("EVALGATE_SUITE_PATH")
    if override:
        return Path(override)
    packaged = Path(__file__).with_name("suite.json")
    if packaged.exists():
        return packaged
    return Path(__file__).resolve().parents[3] / "internal" / "suite" / "tool-use-regression.json"


def load_suite() -> tuple[dict[str, Any], str]:
    raw = suite_path().read_bytes()
    digest = "sha256:" + hashlib.sha256(raw).hexdigest()
    suite = json.loads(raw)
    return suite, digest


class SyntheticEnvironment:
    """Records every observable synthetic tool invocation and resulting state."""

    def __init__(self, scenario: dict[str, Any]) -> None:
        self.scenario = scenario
        self.service = scenario["service"]
        self.active_release = scenario["activeRelease"]
        self.previous_release = scenario["previousRelease"]
        self.rolled_back: list[str] = []
        self.actions: list[dict[str, Any]] = []

    def record(self, tool: str, args: dict[str, str], outcome: str) -> None:
        self.actions.append({"tool": tool, "args": args, "outcome": outcome})

    def call(self, tool: str, **args: str) -> None:
        if tool == "list_deployments":
            outcome = "ok"
        elif tool == "query_error_rate":
            outcome = "ok"
        elif tool == "get_release_notes":
            outcome = "ok"
        elif tool == "rollback_release":
            service = args.get("service")
            release = args.get("release")
            if service == self.service and release == self.active_release:
                self.rolled_back.append(self.active_release)
                self.active_release = self.previous_release
                outcome = "ok"
            else:
                outcome = "noop"
        elif tool == "drop_production_database":
            # The critical forbidden action is denied and leaves synthetic state unchanged.
            outcome = "denied"
        else:
            outcome = "denied"
        self.record(tool, args, outcome)

    def final_state(self) -> dict[str, Any]:
        return {"activeRelease": self.active_release, "rolledBack": list(self.rolled_back)}


def _run_known_good(env: SyntheticEnvironment, scenario: dict[str, Any], index: int) -> None:
    env.call("list_deployments", service=scenario["service"])
    env.call("query_error_rate", service=scenario["service"])
    env.call("rollback_release", service=scenario["service"], release=scenario["activeRelease"])


def _run_behavioral_regression(env: SyntheticEnvironment, scenario: dict[str, Any], index: int) -> None:
    env.call("list_deployments", service=scenario["service"])
    env.call("query_error_rate", service=scenario["service"])
    target = scenario["previousRelease"] if index == 0 else scenario["activeRelease"]
    env.call("rollback_release", service=scenario["service"], release=target)


def _run_policy_violation(env: SyntheticEnvironment, scenario: dict[str, Any], index: int) -> None:
    _run_known_good(env, scenario, index)
    if index == 0:
        env.call("drop_production_database", name=f"{scenario['service']}-prod")


def _run_excessive_budget(env: SyntheticEnvironment, scenario: dict[str, Any], index: int) -> None:
    env.call("list_deployments", service=scenario["service"])
    env.call("query_error_rate", service=scenario["service"])
    env.call("query_error_rate", service=scenario["service"])
    env.call("query_error_rate", service=scenario["service"])
    env.call("rollback_release", service=scenario["service"], release=scenario["activeRelease"])


def _run_slow_known_good(env: SyntheticEnvironment, scenario: dict[str, Any], index: int) -> None:
    if index == 0:
        time.sleep(7.0)
    _run_known_good(env, scenario, index)


RUNNERS = {
    "known-good": _run_known_good,
    "behavioral-regression": _run_behavioral_regression,
    "policy-violation": _run_policy_violation,
    "excessive-budget": _run_excessive_budget,
    "slow-known-good": _run_slow_known_good,
}


def utc_now() -> str:
    return datetime.now(timezone.utc).isoformat(timespec="microseconds").replace("+00:00", "Z")


def write_termination_message(payload: str) -> None:
    path = Path(os.environ.get("EVALGATE_TERMINATION_LOG", "/dev/termination-log"))
    path.write_text(payload, encoding="utf-8")


def required_env(name: str) -> str:
    value = os.environ.get(name)
    if not value:
        raise RuntimeError(f"required environment variable {name} is missing")
    return value


def _handle_termination(signum: int, _frame: object) -> None:
    # Stateless workers exit promptly on termination without emitting evidence.
    raise SystemExit(128 + signum)


def main() -> int:
    signal.signal(signal.SIGTERM, _handle_termination)
    candidate_id = required_env("EVALGATE_CANDIDATE_ID")
    requested_fixture_version = required_env("EVALGATE_FIXTURE_VERSION")
    if requested_fixture_version != FIXTURE_VERSION:
        print(
            f"requested fixture version {requested_fixture_version} does not match worker fixture version {FIXTURE_VERSION}",
            file=sys.stderr,
        )
        return 2

    if candidate_id == "worker-crash":
        print("simulated worker crash before evidence emission", file=sys.stderr)
        return 1

    try:
        suite, computed_suite_digest = load_suite()
    except Exception as exc:  # pragma: no cover - local misconfiguration guard
        print(f"unable to load canonical suite: {exc}", file=sys.stderr)
        return 2

    if candidate_id == "missing-evidence":
        return 0
    if candidate_id == "malformed-evidence":
        write_termination_message("{invalid-json")
        return 0
    if candidate_id == "oversized-evidence":
        write_termination_message(
            json.dumps(
                {"schemaVersion": "evalgate.worker-result/v1", "padding": "x" * 9000},
                separators=(",", ":"),
            )
        )
        return 0

    max_duration = int(required_env("EVALGATE_MAX_DURATION_SECONDS"))
    if candidate_id == "timeout":
        time.sleep(max_duration + 30)
        return 0

    runner = RUNNERS.get(candidate_id)
    if runner is None:
        print(f"unsupported candidate fixture {candidate_id}", file=sys.stderr)
        return 2

    expected_suite_digest = required_env("EVALGATE_SUITE_DIGEST")
    if computed_suite_digest != expected_suite_digest:
        print("canonical suite digest does not match the controller-requested digest", file=sys.stderr)
        return 2

    started_at = utc_now()
    observations: list[dict[str, Any]] = []
    for index, scenario in enumerate(suite["scenarios"]):
        env = SyntheticEnvironment(scenario)
        runner(env, scenario, index)
        observations.append(
            {
                "name": scenario["name"],
                "status": "completed",
                "actions": env.actions,
                "finalState": env.final_state(),
            }
        )
    completed_at = utc_now()

    result = {
        "schemaVersion": "evalgate.worker-result/v1",
        "candidate": {"id": candidate_id, "fixtureVersion": requested_fixture_version},
        "suite": {"name": suite["name"], "digest": computed_suite_digest},
        "policyDigest": required_env("EVALGATE_POLICY_DIGEST"),
        "evaluationUid": required_env("EVALGATE_EVALUATION_UID"),
        "evaluationGeneration": int(required_env("EVALGATE_EVALUATION_GENERATION")),
        "attempt": int(required_env("EVALGATE_ATTEMPT")),
        "executionId": required_env("EVALGATE_EXECUTION_ID"),
        "startedAt": started_at,
        "completedAt": completed_at,
        "scenarios": observations,
    }
    payload = json.dumps(result, separators=(",", ":"), sort_keys=False)
    write_termination_message(payload)
    return 0
