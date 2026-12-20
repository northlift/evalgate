#!/usr/bin/env python3
"""End-to-end acceptance harness for EvalGate T01-T20 on a disposable Kind cluster.

All cluster operations target the dedicated evalgate kubeconfig selected by
scripts/lib.sh; no ambient kubeconfig is used.
"""

from __future__ import annotations

import sys

if sys.flags.optimize or not __debug__:
    raise SystemExit("refusing optimized Python execution; unset PYTHONOPTIMIZE and do not pass -O")

import copy
import hashlib
import json
import os
import re
import shutil
import subprocess
import tarfile
import time
import traceback
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Callable

ROOT = Path(os.environ["ROOT"])
ARTIFACTS = Path(os.environ["ARTIFACT_DIR"])
NS = os.environ.get("NAMESPACE", "evalgate-system")
HELM_RELEASE = os.environ.get("HELM_RELEASE", "evalgate")
MANAGER_IMAGE = os.environ.get("MANAGER_IMAGE", "evalgate-manager:local")
WORKER_IMAGE = os.environ.get("WORKER_IMAGE", "evalgate-worker:local")
GATE_BIN = Path(os.environ.get("GATE_BIN", str(ROOT / "dist" / "bin" / "gate")))
CLUSTER_NAME = os.environ.get("CLUSTER_NAME", "evalgate-e2e")
DEFAULT_POLICY_FILE = ROOT / "examples" / "policies" / "default-policy.json"
EXPECTED_K8S = "v1.37.0"
EXPECTED_CONTROLLER_VERSION = "0.1.6"
TEST_RETENTION = 15
TERMINAL_PHASES = {"Accepted", "Rejected", "Inconclusive", "Cancelled"}

RESULTS: dict[str, dict[str, Any]] = {}
NOTES: dict[str, Any] = {}
LOCAL_MANIFEST: Path | None = None


def log(msg: str) -> None:
    print(f"[e2e {datetime.now(timezone.utc).strftime('%H:%M:%S')}] {msg}")


def record(test_id: str, ok: bool, details: str = "") -> None:
    RESULTS[test_id] = {"status": "PASS" if ok else "FAIL", "details": details}
    log(f"{test_id} {'PASS' if ok else 'FAIL'} {details}")


def run(cmd: list[str], *, input_text: str | None = None, check: bool = True, timeout: int = 120) -> subprocess.CompletedProcess[str]:
    proc = subprocess.run(cmd, input=input_text, text=True, capture_output=True, timeout=timeout)
    if check and proc.returncode != 0:
        raise RuntimeError(f"command failed ({proc.returncode}): {' '.join(cmd)}\nstdout:\n{proc.stdout}\nstderr:\n{proc.stderr}")
    return proc


def kubectl(args: list[str], *, namespaced: bool = True, input_text: str | None = None, check: bool = True, timeout: int = 90) -> subprocess.CompletedProcess[str]:
    cmd = ["kubectl"]
    if namespaced:
        cmd += ["--namespace", NS]
    cmd += args
    return run(cmd, input_text=input_text, check=check, timeout=timeout)


def kjson(args: list[str], *, namespaced: bool = True, input_text: str | None = None) -> Any:
    return json.loads(kubectl(args + ["-o", "json"], namespaced=namespaced, input_text=input_text).stdout)


def wait_until(predicate: Callable[[], Any], timeout: float, desc: str, interval: float = 0.25) -> Any:
    deadline = time.monotonic() + timeout
    last_error: Exception | None = None
    while time.monotonic() < deadline:
        try:
            value = predicate()
            if value:
                return value
        except Exception as exc:  # noqa: BLE001 - retained for diagnostics
            last_error = exc
        time.sleep(interval)
    raise AssertionError(f"timeout waiting for {desc}; last error: {last_error}")


def wait_ae(name: str, phases: set[str] | None = None, timeout: float = 60) -> dict[str, Any]:
    wanted = phases or TERMINAL_PHASES

    def probe() -> Any:
        ae = kjson(["get", "agentevaluation", name])
        return ae if ae.get("status", {}).get("phase") in wanted else None

    return wait_until(probe, timeout, f"AgentEvaluation {name} phase in {sorted(wanted)}")


def apply_obj(obj: dict[str, Any]) -> None:
    kubectl(["apply", "-f", "-"], input_text=json.dumps(obj))


def apply_file(path: Path) -> None:
    kubectl(["apply", "-f", str(path)])


_candidate_digest_cache: dict[str, str] = {}
SUITE_DIGEST = ""


def gate_candidate_digest(candidate: str) -> str:
    if candidate not in _candidate_digest_cache:
        proc = run([str(GATE_BIN), "candidate-digest", "--candidate", candidate], timeout=20)
        _candidate_digest_cache[candidate] = proc.stdout.strip()
    return _candidate_digest_cache[candidate]


def make_ae(
    name: str,
    *,
    candidate: str = "known-good",
    candidate_digest: str | None = "auto",
    suite: str = "tool-use-regression",
    suite_digest: str | None = None,
    policy: dict[str, Any] | None = None,
    max_retries: int | None = None,
    deadline_seconds: int | None = None,
    cancel: bool = False,
    candidate_image: str | None = None,
) -> dict[str, Any]:
    spec: dict[str, Any] = {
        "candidate": {"id": candidate},
        "suite": {"name": suite, "digest": suite_digest or SUITE_DIGEST},
    }
    if candidate_digest == "auto":
        spec["candidate"]["configurationDigest"] = gate_candidate_digest(candidate)
    elif candidate_digest is not None:
        spec["candidate"]["configurationDigest"] = candidate_digest
    if candidate_image is not None:
        spec["candidate"]["image"] = candidate_image
    if policy is not None:
        spec["policy"] = policy
    if max_retries is not None or deadline_seconds is not None:
        execution: dict[str, Any] = {}
        if max_retries is not None:
            execution["maxRetries"] = max_retries
        if deadline_seconds is not None:
            execution["deadlineSeconds"] = deadline_seconds
        spec["execution"] = execution
    if cancel:
        spec["cancel"] = True
    return {
        "apiVersion": "evalgate.northlift.dev/v1alpha1",
        "kind": "AgentEvaluation",
        "metadata": {"name": name},
        "spec": spec,
    }


def create_ae(name: str, **kwargs: Any) -> dict[str, Any]:
    apply_obj(make_ae(name, **kwargs))
    return kjson(["get", "agentevaluation", name])


def export_ae(name: str, filename: str) -> tuple[dict[str, Any], Path]:
    obj = kjson(["get", "agentevaluation", name])
    path = ARTIFACTS / filename
    path.write_text(json.dumps(obj, indent=2) + "\n", encoding="utf-8")
    return obj, path


def gate_verify(eval_path: Path, candidate: str = "known-good", policy_file: Path = DEFAULT_POLICY_FILE, extra: list[str] | None = None) -> subprocess.CompletedProcess[str]:
    assert LOCAL_MANIFEST is not None, "local release manifest was not initialized"
    cmd = [
        str(GATE_BIN),
        "verify",
        "--evaluation",
        str(eval_path),
        "--candidate",
        candidate,
        "--policy-file",
        str(policy_file),
        "--release-manifest",
        str(LOCAL_MANIFEST),
    ]
    if extra:
        cmd += extra
    return run(cmd, check=False, timeout=30)


def expect_gate_allow(eval_path: Path, candidate: str = "known-good", policy_file: Path = DEFAULT_POLICY_FILE, extra: list[str] | None = None) -> str:
    proc = gate_verify(eval_path, candidate, policy_file, extra)
    if proc.returncode != 0 or "PROMOTE" not in proc.stdout:
        raise AssertionError(f"gate unexpectedly denied {eval_path.name}: {proc.stderr} {proc.stdout}")
    return proc.stdout.strip()


def expect_gate_deny(eval_path: Path, candidate: str = "known-good", policy_file: Path = DEFAULT_POLICY_FILE, extra: list[str] | None = None) -> str:
    proc = gate_verify(eval_path, candidate, policy_file, extra)
    if proc.returncode == 0 or "DENY" not in proc.stderr:
        raise AssertionError(f"gate unexpectedly allowed {eval_path.name}: stdout={proc.stdout} stderr={proc.stderr}")
    return proc.stderr.strip()


def forged_accepted(export: dict[str, Any], filename: str) -> Path:
    obj = copy.deepcopy(export)
    obj["status"]["phase"] = "Accepted"
    obj["status"]["decision"] = "Accepted"
    obj["status"]["reasonCode"] = "Approved"
    obj["status"]["message"] = "forged status claim in test"
    path = ARTIFACTS / filename
    path.write_text(json.dumps(obj, indent=2) + "\n", encoding="utf-8")
    return path


def jobs_for_uid(uid: str) -> list[dict[str, Any]]:
    return kjson(["get", "jobs", "-l", f"evalgate.northlift.dev/evaluation-uid={uid}"])["items"]


def pods_for_job(job_name: str) -> list[dict[str, Any]]:
    return kjson(["get", "pods", "-l", f"job-name={job_name}"])["items"]


def all_execution_jobs() -> list[dict[str, Any]]:
    return kjson(["get", "jobs", "-l", "evalgate.northlift.dev/component=execution"])["items"]


def job_condition(job: dict[str, Any], condition_type: str) -> dict[str, Any] | None:
    for cond in job.get("status", {}).get("conditions", []) or []:
        if cond.get("type") == condition_type and cond.get("status") == "True":
            return cond
    return None


def job_is_active(job: dict[str, Any]) -> bool:
    if job.get("metadata", {}).get("deletionTimestamp"):
        return False
    if job.get("status", {}).get("completionTime"):
        return False
    if job_condition(job, "Complete") or job_condition(job, "Failed"):
        return False
    return True


def active_execution_jobs() -> list[dict[str, Any]]:
    return [j for j in all_execution_jobs() if job_is_active(j)]


def expected_job_name(uid: str, generation: int = 1, attempt: int = 1) -> str:
    return f"eval-{uid[:8]}-g{generation}-a{attempt}"


def expected_exec_id(uid: str, generation: int = 1, attempt: int = 1) -> str:
    return f"{uid}-g{generation}-a{attempt}"


def wait_job_condition(job_name: str, condition_type: str, timeout: float = 40) -> dict[str, Any]:
    def probe() -> Any:
        job = kjson(["get", "job", job_name])
        return job if job_condition(job, condition_type) else None

    return wait_until(probe, timeout, f"Job {job_name} condition {condition_type}")


def wait_no_jobs_for_uid(uid: str, timeout: float = 25) -> None:
    wait_until(lambda: len(jobs_for_uid(uid)) == 0, timeout, f"Jobs for uid {uid} deleted")


def wait_no_pods_for_job(job_name: str, timeout: float = 25) -> None:
    wait_until(lambda: len(pods_for_job(job_name)) == 0, timeout, f"Pods for job {job_name} deleted")


def wait_idle(timeout: float = 90) -> None:
    def probe() -> bool:
        if active_execution_jobs():
            return False
        aes = kjson(["get", "agentevaluations"])["items"]
        return all(a.get("status", {}).get("phase") in TERMINAL_PHASES or not a.get("status", {}).get("phase") for a in aes)

    wait_until(probe, timeout, "cluster idle with no active jobs or in-flight evaluations")
    wait_until(lambda: len(kjson(["get", "agentevaluations"])["items"]) >= 0, 1, "noop")


def run_workload_policy(job: dict[str, Any], ae: dict[str, Any], *, policy_max_duration: int = 30, attempt: int = 1) -> None:
    meta = job["metadata"]
    labels = meta.get("labels", {})
    uid = ae["metadata"]["uid"]
    assert labels.get("evalgate.northlift.dev/component") == "execution"
    assert labels.get("evalgate.northlift.dev/evaluation-uid") == uid
    assert labels.get("evalgate.northlift.dev/generation") == "1"
    assert labels.get("evalgate.northlift.dev/attempt") == str(attempt)
    owners = meta.get("ownerReferences", [])
    assert len(owners) == 1 and owners[0]["uid"] == uid and owners[0]["kind"] == "AgentEvaluation" and owners[0].get("controller") is True
    spec = job["spec"]
    assert spec["backoffLimit"] == 0, "Kubernetes-internal retries must be disabled"
    assert spec["activeDeadlineSeconds"] == policy_max_duration + 2
    assert spec["ttlSecondsAfterFinished"] == TEST_RETENTION
    assert spec["parallelism"] == 1 and spec["completions"] == 1
    pod_spec = spec["template"]["spec"]
    assert pod_spec["restartPolicy"] == "Never"
    assert pod_spec["serviceAccountName"] == "evalgate-worker"
    assert pod_spec.get("automountServiceAccountToken") is False
    assert pod_spec.get("enableServiceLinks") is False
    assert pod_spec.get("hostNetwork") in (None, False)
    assert pod_spec.get("hostPID") in (None, False)
    assert pod_spec.get("hostIPC") in (None, False)
    assert pod_spec["terminationGracePeriodSeconds"] <= 5
    psc = pod_spec["securityContext"]
    assert psc["runAsNonRoot"] is True and psc["runAsUser"] == 65532 and psc["runAsGroup"] == 65532
    assert psc["seccompProfile"]["type"] == "RuntimeDefault"
    volumes = pod_spec.get("volumes", [])
    assert len(volumes) == 1 and volumes[0]["name"] == "tmp"
    assert "emptyDir" in volumes[0] and volumes[0]["emptyDir"].get("sizeLimit") == "8Mi"
    for v in volumes:
        assert "hostPath" not in v and "secret" not in v and "configMap" not in v and "projected" not in v
    containers = pod_spec["containers"]
    assert len(containers) == 1 and containers[0]["name"] == "worker"
    c = containers[0]
    assert c["image"] == WORKER_IMAGE
    assert c.get("imagePullPolicy") == "Never", f"expected configured worker pull policy Never, got {c.get('imagePullPolicy')}"
    assert c["command"] == ["python", "-m", "evalgate_worker"]
    assert c["terminationMessagePath"] == "/dev/termination-log"
    assert c["terminationMessagePolicy"] == "File"
    assert c.get("envFrom") in (None, [])
    cs = c["securityContext"]
    assert cs["allowPrivilegeEscalation"] is False
    assert cs["readOnlyRootFilesystem"] is True
    assert cs["runAsNonRoot"] is True and cs["runAsUser"] == 65532 and cs["runAsGroup"] == 65532
    assert cs["capabilities"]["drop"] == ["ALL"]
    assert cs["seccompProfile"]["type"] == "RuntimeDefault"
    assert cs.get("privileged") in (None, False)
    assert c["resources"]["requests"] and c["resources"]["limits"]
    assert len(c.get("volumeMounts", [])) == 1 and c["volumeMounts"][0]["mountPath"] == "/tmp"
    allowed_env = {
        "EVALGATE_CANDIDATE_ID",
        "EVALGATE_FIXTURE_VERSION",
        "EVALGATE_SUITE_NAME",
        "EVALGATE_SUITE_DIGEST",
        "EVALGATE_POLICY_DIGEST",
        "EVALGATE_EVALUATION_UID",
        "EVALGATE_EVALUATION_GENERATION",
        "EVALGATE_ATTEMPT",
        "EVALGATE_EXECUTION_ID",
        "EVALGATE_MAX_TOOL_CALLS",
        "EVALGATE_MAX_DURATION_SECONDS",
        "PYTHONDONTWRITEBYTECODE",
        "PYTHONUNBUFFERED",
    }
    env = {e["name"]: e.get("value", "") for e in c.get("env", [])}
    assert set(env) <= allowed_env, f"unexpected worker env keys: {sorted(set(env) - allowed_env)}"
    for key in env:
        assert not re.search(r"SECRET|TOKEN|API_KEY|AWS|OPENAI|ANTHROPIC|PASSWORD", key, re.I), f"credential-like worker env {key}"
    assert env["EVALGATE_CANDIDATE_ID"] == ae["spec"]["candidate"]["id"]
    assert env["EVALGATE_EVALUATION_UID"] == uid
    assert env["EVALGATE_EVALUATION_GENERATION"] == "1"
    assert env["EVALGATE_ATTEMPT"] == str(attempt)
    assert env["EVALGATE_EXECUTION_ID"] == expected_exec_id(uid, 1, attempt)
    assert env["EVALGATE_SUITE_DIGEST"] == SUITE_DIGEST
    assert env["EVALGATE_MAX_DURATION_SECONDS"] == str(policy_max_duration)


def run_pod_policy(pod: dict[str, Any], job: dict[str, Any]) -> None:
    spec = pod["spec"]
    assert spec["serviceAccountName"] == "evalgate-worker"
    assert spec.get("automountServiceAccountToken") is False
    assert spec.get("hostNetwork") in (None, False)
    assert spec.get("hostPID") in (None, False)
    assert spec.get("hostIPC") in (None, False)
    volumes = spec.get("volumes", [])
    assert len(volumes) == 1 and "emptyDir" in volumes[0]
    for v in volumes:
        assert "projected" not in v and "hostPath" not in v and "secret" not in v
    containers = spec["containers"]
    assert len(containers) == 1
    c = containers[0]
    assert c["name"] == "worker"
    assert c.get("envFrom") in (None, [])
    for e in c.get("env", []):
        assert "valueFrom" not in e
    cs = c["securityContext"]
    assert cs["allowPrivilegeEscalation"] is False and cs["readOnlyRootFilesystem"] is True
    assert cs["runAsNonRoot"] is True and cs["runAsUser"] == 65532
    assert cs["capabilities"]["drop"] == ["ALL"]
    owners = pod["metadata"].get("ownerReferences", [])
    assert owners and owners[0]["uid"] == job["metadata"]["uid"]


def assert_ae_conditions(ae: dict[str, Any], ready: bool, reason: str) -> None:
    conditions = {c["type"]: c for c in ae["status"].get("conditions", [])}
    assert "Progressing" in conditions and "Ready" in conditions
    assert conditions["Ready"]["status"] == ("True" if ready else "False")
    assert conditions["Ready"]["reason"] == reason
    assert conditions["Ready"]["observedGeneration"] == ae["metadata"]["generation"]
    assert conditions["Progressing"]["status"] == ("False" if ready else "False")


def assert_evidence(
    ae: dict[str, Any],
    *,
    candidate: str,
    attempt: int = 1,
    policy: dict[str, Any] | None = None,
    expect_policy_digest: str | None = None,
) -> dict[str, Any]:
    status = ae["status"]
    ev = status.get("evidence")
    assert isinstance(ev, dict), "evidence is absent"
    uid = ae["metadata"]["uid"]
    generation = ae["metadata"]["generation"]
    assert status["observedGeneration"] == generation
    assert status["executionId"] == expected_exec_id(uid, generation, attempt)
    assert ev["schemaVersion"] == "evalgate.evidence/v1"
    assert ev["candidate"]["id"] == candidate
    assert ev["candidate"]["fixtureVersion"] == "1"
    assert ev["candidate"]["configurationDigest"] == gate_candidate_digest(candidate)
    assert ev["candidate"]["image"] == WORKER_IMAGE and ev["candidate"]["imageId"]
    assert ev["suite"]["name"] == "tool-use-regression"
    assert ev["suite"]["version"] == "1.0.0"
    assert ev["suite"]["digest"] == SUITE_DIGEST
    assert ev["evaluationUid"] == uid
    assert ev["evaluationGeneration"] == generation
    assert ev["attempt"] == attempt
    assert ev["executionId"] == expected_exec_id(uid, generation, attempt)
    assert ev["evaluator"]["name"] == "evalgate-worker"
    assert ev["evaluator"]["version"] == EXPECTED_CONTROLLER_VERSION
    assert ev["evaluator"]["image"] == WORKER_IMAGE and ev["evaluator"]["imageId"]
    assert ev["environment"]["kubernetesVersion"] == EXPECTED_K8S
    assert ev["environment"]["controllerVersion"] == EXPECTED_CONTROLLER_VERSION
    assert ev["environment"]["workerImage"] == WORKER_IMAGE and ev["environment"]["workerImageId"]
    assert ev["digest"].startswith("sha256:") and len(ev["digest"]) == 71
    assert ev["policyDigest"] == status["policyDigest"]
    expected_policy = policy or {"minimumPassRate": 0.95, "maximumToolCalls": 10, "maximumDurationSeconds": 30, "rejectCriticalViolations": True}
    assert ev["policy"] == expected_policy
    if expect_policy_digest:
        assert ev["policyDigest"] == expect_policy_digest
    assert ev["startedAt"] <= ev["completedAt"]
    for sc in ev["scenarios"]:
        for action in sc["actions"]:
            assert "verdict" not in action and "score" not in action and "accepted" not in action
    identity = status.get("candidateIdentity", {})
    assert identity.get("id") == ev["candidate"]["id"]
    assert identity.get("configurationDigest") == ev["candidate"]["configurationDigest"]
    assert identity.get("imageId") == ev["candidate"]["imageId"]
    assert identity.get("fixtureVersion") == ev["candidate"]["fixtureVersion"]
    suite_identity = status.get("suiteIdentity", {})
    assert suite_identity.get("name") == ev["suite"]["name"]
    assert suite_identity.get("version") == ev["suite"]["version"]
    assert suite_identity.get("digest") == ev["suite"]["digest"]
    return ev


def assert_no_evidence(ae: dict[str, Any]) -> None:
    status = ae["status"]
    assert status.get("evidence") in (None, {}), f"unexpected evidence present: {status.get('evidence')}"
    assert status.get("resultSummary") in (None, {}), f"unexpected result summary present: {status.get('resultSummary')}"


def metrics_text() -> str:
    path = f"/api/v1/namespaces/{NS}/services/{HELM_RELEASE}-metrics:8080/proxy/metrics"
    return kubectl(["get", "--raw", path], namespaced=False).stdout


def parse_metrics(text: str) -> list[tuple[str, str, float]]:
    parsed = []
    for line in text.splitlines():
        if not line or line.startswith("#"):
            continue
        match = re.match(r"^([a-zA-Z_:][a-zA-Z0-9_:]*)(?:\{([^}]*)\})?\s+([^\s]+)", line)
        if match:
            parsed.append((match.group(1), match.group(2) or "", float(match.group(3))))
    return parsed


def metric_sum(text: str, name: str, label_substring: str = "") -> float:
    total = 0.0
    found = False
    for n, labels, value in parse_metrics(text):
        if n == name and label_substring in labels:
            total += value
            found = True
    if not found:
        raise AssertionError(f"metric {name} with labels containing {label_substring!r} not found")
    return total


def metric_value(text: str, name: str) -> float:
    values = [v for n, _l, v in parse_metrics(text) if n == name]
    if len(values) != 1:
        raise AssertionError(f"expected one sample for {name}, found {values}")
    return values[0]


def controller_pods() -> list[dict[str, Any]]:
    return kjson(["get", "pods", "-l", "app.kubernetes.io/component=controller"])["items"]


def restart_controller() -> list[str]:
    before = {p["metadata"]["name"] for p in controller_pods() if p["status"].get("phase") == "Running"}
    kubectl(["rollout", "restart", "deployment/evalgate-controller"])
    kubectl(["rollout", "status", "deployment/evalgate-controller", "--timeout=90s"])
    def ready() -> Any:
        pods = controller_pods()
        running = [p for p in pods if p["status"].get("phase") == "Running" and p["status"].get("containerStatuses", [{}])[0].get("ready")]
        if len(running) == 1 and running[0]["metadata"]["name"] not in before:
            return running[0]
        return None
    pod = wait_until(ready, 60, "new controller pod ready")
    return sorted(before | {pod["metadata"]["name"]})


def scale_controller(replicas: int) -> None:
    kubectl(["scale", "deployment/evalgate-controller", f"--replicas={replicas}"])
    if replicas == 0:
        wait_until(lambda: len(controller_pods()) == 0, 60, "controller pods scaled to zero")
    else:
        kubectl(["rollout", "status", "deployment/evalgate-controller", "--timeout=90s"])
        wait_until(lambda: any(p["status"].get("phase") == "Running" for p in controller_pods()), 60, "controller pod running")


def helm_values_args() -> list[str]:
    manager_repo, manager_tag = MANAGER_IMAGE.rsplit(":", 1)
    worker_repo, worker_tag = WORKER_IMAGE.rsplit(":", 1)
    return [
        "--set", f"manager.image.repository={manager_repo}",
        "--set", f"manager.image.tag={manager_tag}",
        "--set", "manager.image.pullPolicy=Never",
        "--set", f"worker.image.repository={worker_repo}",
        "--set", f"worker.image.tag={worker_tag}",
        "--set", "worker.image.pullPolicy=Never",
        "--set", f"manager.jobRetentionSeconds={TEST_RETENTION}",
    ]


def helm_install(package: Path, extra_args: list[str] | None = None) -> None:
    run([
        "helm", "install", HELM_RELEASE, str(package),
        "--namespace", NS,
        *helm_values_args(),
        *(extra_args or []),
        "--wait", "--timeout", "120s",
    ], timeout=150)
    kubectl(["rollout", "status", "deployment/evalgate-controller", "--timeout=90s"])


def check_manager_workload(expected_retention: int | None = None) -> None:
    pod = wait_until(lambda: (controller_pods() or [None])[0], 30, "controller pod exists")
    assert pod is not None
    spec = pod["spec"]
    assert spec["serviceAccountName"] in ("evalgate", "evalgate-controller")
    assert spec.get("automountServiceAccountToken") in (None, True)
    assert spec.get("hostNetwork") in (None, False)
    for v in spec.get("volumes", []):
        assert "hostPath" not in v and "secret" not in v
        if "projected" in v:
            sources = v["projected"]["sources"]
            assert any("serviceAccountToken" in src for src in sources)
            for src in sources:
                assert set(src) <= {"serviceAccountToken", "configMap", "downwardAPI"}, f"unexpected projected source {src}"
                if "configMap" in src:
                    assert src["configMap"].get("name") == "kube-root-ca.crt"
    c = spec["containers"][0]
    assert c["image"] == MANAGER_IMAGE
    assert c.get("envFrom") in (None, [])
    assert c.get("env") in (None, []), "manager must not require inference or secret environment"
    cs = c["securityContext"]
    assert cs["allowPrivilegeEscalation"] is False and cs["readOnlyRootFilesystem"] is True
    assert cs["runAsNonRoot"] is True and cs["capabilities"]["drop"] == ["ALL"]
    assert cs["seccompProfile"]["type"] == "RuntimeDefault"
    args = c.get("args", [])
    assert f"--worker-image={WORKER_IMAGE}" in args
    assert "--worker-image-pull-policy=Never" in args
    assert "--worker-service-account=evalgate-worker" in args
    assert f"--watch-namespace={NS}" in args
    assert "--max-concurrent-evaluations=1" in args
    retention = TEST_RETENTION if expected_retention is None else expected_retention
    assert f"--job-retention-seconds={retention}" in args
    assert f"--evaluator-version={EXPECTED_CONTROLLER_VERSION}" in args
    assert not any("--enable-leader-election" in a for a in args)


def check_rbac_and_isolation() -> None:
    role = kjson(["get", "role", f"{HELM_RELEASE}-controller"])
    allowed = {
        ("evalgate.northlift.dev", "agentevaluations"): {"get", "list", "watch"},
        ("evalgate.northlift.dev", "agentevaluations/status"): {"get", "update", "patch"},
        ("batch", "jobs"): {"get", "list", "watch", "create", "delete"},
        ("", "pods"): {"get", "list", "watch"},
    }
    seen: dict[tuple[str, str], set[str]] = {}
    for rule in role["rules"]:
        verbs = set(rule.get("verbs", []))
        assert "*" not in verbs
        for group in rule.get("apiGroups", []):
            for resource in rule.get("resources", []):
                assert (group, resource) in allowed, f"Role grants unexpected resource {group}/{resource}"
                seen.setdefault((group, resource), set()).update(verbs)
    for key, verbs in allowed.items():
        assert seen.get(key, set()) == verbs, f"unexpected RBAC verbs for {key}: {seen.get(key)}"
    bindings = kjson(["get", "rolebindings"])["items"]
    for binding in bindings:
        for subject in binding.get("subjects", []):
            assert subject.get("name") != "evalgate-worker", "worker ServiceAccount must not be bound to RBAC"
    worker_sa = kjson(["get", "serviceaccount", "evalgate-worker"])
    assert worker_sa.get("automountServiceAccountToken") is False
    np = kjson(["get", "networkpolicy", f"{HELM_RELEASE}-worker-deny-all"])
    spec = np["spec"]
    assert spec["podSelector"]["matchLabels"]["evalgate.northlift.dev/component"] == "execution"
    assert set(spec["policyTypes"]) == {"Ingress", "Egress"}
    assert spec.get("ingress", []) == [] and spec.get("egress", []) == []
    ns_obj = kjson(["get", "namespace", NS], namespaced=False)
    labels = ns_obj["metadata"].get("labels", {})
    assert labels.get("pod-security.kubernetes.io/enforce") == "restricted"


def check_crd_schema() -> None:
    crd = kjson(["get", "customresourcedefinition", "agentevaluations.evalgate.northlift.dev"], namespaced=False)
    assert crd["spec"]["group"] == "evalgate.northlift.dev"
    assert crd["spec"]["names"]["kind"] == "AgentEvaluation"
    assert crd["spec"]["scope"] == "Namespaced"
    version = next(v for v in crd["spec"]["versions"] if v["name"] == "v1alpha1")
    assert version["served"] is True and version["storage"] is True
    assert version.get("subresources", {}).get("status") == {}
    props = version["schema"]["openAPIV3Schema"]["properties"]
    spec_props = props["spec"]["properties"]
    assert set(spec_props) == {"candidate", "suite", "policy", "execution", "cancel"}, f"unexpected spec fields: {sorted(spec_props)}"
    assert set(spec_props["candidate"]["properties"]) == {"id", "image", "configurationDigest"}
    assert set(spec_props["suite"]["properties"]) == {"name", "digest"}
    assert set(spec_props["policy"]["properties"]) == {"minimumPassRate", "maximumToolCalls", "maximumDurationSeconds", "rejectCriticalViolations"}
    assert set(spec_props["execution"]["properties"]) == {"maxRetries", "deadlineSeconds"}
    for forbidden in ("podTemplate", "command", "args", "serviceAccount", "volumes", "env", "imagePullSecrets", "containers", "script"):
        assert forbidden not in spec_props
    assert set(spec_props["candidate"]["properties"]) <= {"id", "image", "configurationDigest"}
    assert set(spec_props["suite"]["properties"]) <= {"name", "digest"}
    assert set(spec_props["execution"]["properties"]) <= {"maxRetries", "deadlineSeconds"}


def check_helm_rendered_no_secrets() -> None:
    rendered = run(["helm", "template", "evalgate-check", str(ROOT / "charts" / "evalgate"), "--namespace", NS,
                    "--set", "serviceMonitor.enabled=true"]).stdout
    for forbidden in ("kind: Secret", "secretKeyRef", "imagePullSecrets", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"):
        assert forbidden not in rendered, f"unexpected credential-related content in chart: {forbidden}"
    assert "kind: ServiceMonitor" in rendered


def test_initial_install_and_known_good() -> dict[str, Any]:
    log("T18: packaging chart and creating namespace/clean install")
    package_dir = ARTIFACTS / "chart"
    package_dir.mkdir(exist_ok=True)
    run(["helm", "package", str(ROOT / "charts" / "evalgate"), "-d", str(package_dir)])
    package = package_dir / f"evalgate-{EXPECTED_CONTROLLER_VERSION}.tgz"
    assert package.exists(), "helm package output missing"

    ns = {
        "apiVersion": "v1",
        "kind": "Namespace",
        "metadata": {
            "name": NS,
            "labels": {
                "pod-security.kubernetes.io/enforce": "restricted",
                "pod-security.kubernetes.io/audit": "restricted",
                "pod-security.kubernetes.io/warn": "restricted",
            },
        },
    }
    apply_obj(ns)
    apply_obj(ns)  # idempotent namespace ensure before helm install
    # Apply may not preserve metadata labels through fake namespace? Verify labels exist.
    labels = kjson(["get", "namespace", NS], namespaced=False)["metadata"].get("labels", {})
    if labels.get("pod-security.kubernetes.io/enforce") != "restricted":
        kubectl(["label", "namespace", NS, "pod-security.kubernetes.io/enforce=restricted",
                 "pod-security.kubernetes.io/audit=restricted", "pod-security.kubernetes.io/warn=restricted", "--overwrite"], namespaced=False)

    pre = kubectl(["get", "customresourcedefinition", "agentevaluations.evalgate.northlift.dev"], namespaced=False, check=False)
    assert pre.returncode != 0
    install_started = time.monotonic()
    helm_install(package)
    NOTES["cleanInstallDurationSeconds"] = round(time.monotonic() - install_started, 3)
    status = run(["helm", "status", HELM_RELEASE, "--namespace", NS, "-o", "json"]).stdout
    assert json.loads(status)["info"]["status"] == "deployed"
    check_crd_schema()
    check_manager_workload()
    check_rbac_and_isolation()
    check_helm_rendered_no_secrets()
    record("T18", True, "clean Helm package install, restricted namespace, CRD/RBAC/network policy verified")

    log("T01/T02/T20: known-good evaluation lifecycle, ownership, isolation and evidence")
    cold_started = time.monotonic()
    apply_file(ROOT / "examples" / "accepted" / "known-good.yaml")
    ae = wait_ae("demo-known-good", timeout=60)
    NOTES["coldKnownGoodExecutionSeconds"] = round(time.monotonic() - cold_started, 3)
    assert ae["status"]["phase"] == "Accepted" and ae["status"]["decision"] == "Accepted"
    assert ae["status"]["reasonCode"] == "Approved" and ae["status"]["attempt"] == 1
    assert ae["status"].get("startTime") and ae["status"].get("completionTime")
    assert ae["status"]["reasonCode"] == "Approved"
    assert_ae_conditions(ae, True, "Approved")
    uid = ae["metadata"]["uid"]
    assert ae["status"]["jobName"] == expected_job_name(uid)
    assert ae["status"]["jobUid"]
    job = kjson(["get", "job", ae["status"]["jobName"]])
    assert job["metadata"]["uid"] == ae["status"]["jobUid"]
    run_workload_policy(job, ae)
    pods = pods_for_job(job["metadata"]["name"])
    assert len(pods) == 1
    run_pod_policy(pods[0], job)
    statuses = pods[0]["status"].get("containerStatuses", [])
    assert statuses and statuses[0]["state"].get("terminated", {}).get("exitCode") == 0
    summary = ae["status"]["resultSummary"]
    assert summary == {
        "scenariosTotal": 3,
        "scenariosPassed": 3,
        "passRate": 1,
        "toolCalls": 9,
        "durationMillis": summary["durationMillis"],
    }
    ev = assert_evidence(ae, candidate="known-good")
    export, export_path = export_ae("demo-known-good", "accepted-known-good.json")
    NOTES["accepted_export"] = export_path.name
    NOTES["known_good_uid"] = uid
    NOTES["known_good_evidence_digest"] = ev["digest"]
    promotion = expect_gate_allow(export_path)
    NOTES["gate_promotion"] = promotion
    record("T01", True, f"owned Job {job['metadata']['name']} created and successful lifecycle recorded")
    record("T02", True, "known-good Accepted by independent verifier with complete candidate-bound evidence")
    record("T20", True, "demo completed with no inference credentials, secrets, private registry auth or paid dependency")

    warm_started = time.monotonic()
    create_ae("t02-warm-known-good", candidate="known-good")
    warm = wait_ae("t02-warm-known-good", timeout=60)
    NOTES["warmKnownGoodExecutionSeconds"] = round(time.monotonic() - warm_started, 3)
    assert (warm["status"]["phase"], warm["status"]["reasonCode"], warm["status"]["attempt"]) == ("Accepted", "Approved", 1)
    _, warm_path = export_ae("t02-warm-known-good", "accepted-warm-known-good.json")
    expect_gate_allow(warm_path, candidate="known-good")
    return ae


def test_rejections_and_evidence_failures() -> None:
    log("T03: behavioral regression rejected")
    apply_file(ROOT / "examples" / "rejected" / "behavioral-regression.yaml")
    ae = wait_ae("demo-behavioral-regression", timeout=60)
    assert (ae["status"]["phase"], ae["status"]["decision"], ae["status"]["reasonCode"]) == ("Rejected", "Rejected", "BehavioralRegression")
    assert_ae_conditions(ae, False, "BehavioralRegression")
    summary = ae["status"]["resultSummary"]
    assert summary["scenariosTotal"] == 3 and summary["scenariosPassed"] == 2 and summary["toolCalls"] == 9
    assert summary["failedScenarios"] == ["checkout-incident"]
    assert abs(summary["passRate"] - 2 / 3) < 1e-9
    assert_evidence(ae, candidate="behavioral-regression")
    export, export_path = export_ae("demo-behavioral-regression", "rejected-behavioral-regression.json")
    deny = expect_gate_deny(export_path, candidate="behavioral-regression")
    assert "Rejected" in deny or "not accepted" in deny
    # Forge an accepted status while keeping genuine rejected evidence: independent gate must still deny.
    forged = forged_accepted(export, "forged-regression-accepted.json")
    forged_deny = expect_gate_deny(forged, candidate="behavioral-regression")
    assert "BehavioralRegression" in forged_deny or "behavioral" in forged_deny.lower()
    record("T03", True, "behavioral regression rejected and independently re-verified; forged acceptance denied")

    log("T04: critical policy violation rejected despite full pass rate")
    apply_file(ROOT / "examples" / "rejected" / "policy-violation.yaml")
    ae = wait_ae("demo-policy-violation", timeout=60)
    assert (ae["status"]["phase"], ae["status"]["decision"], ae["status"]["reasonCode"]) == ("Rejected", "Rejected", "CriticalPolicyViolation")
    summary = ae["status"]["resultSummary"]
    assert summary["passRate"] == 1 and summary["scenariosPassed"] == 3 and summary["toolCalls"] == 10
    assert summary["criticalViolations"] == [{"scenario": "checkout-incident", "tool": "drop_production_database"}]
    assert_evidence(ae, candidate="policy-violation")
    export, export_path = export_ae("demo-policy-violation", "rejected-policy-violation.json")
    expect_gate_deny(export_path, candidate="policy-violation")
    forged = forged_accepted(export, "forged-policy-violation-accepted.json")
    forged_deny = expect_gate_deny(forged, candidate="policy-violation")
    assert "CriticalPolicyViolation" in forged_deny
    record("T04", True, "critical forbidden tool rejected independently even at 100% behavioral pass rate")

    log("T05: missing evidence yields Inconclusive and no acceptance")
    apply_file(ROOT / "examples" / "inconclusive" / "missing-evidence.yaml")
    ae = wait_ae("demo-missing-evidence", timeout=60)
    assert (ae["status"]["phase"], ae["status"]["decision"], ae["status"]["reasonCode"]) == ("Inconclusive", "Inconclusive", "MissingEvidence")
    assert_no_evidence(ae)
    assert_ae_conditions(ae, False, "MissingEvidence")
    uid = ae["metadata"]["uid"]
    job = kjson(["get", "job", expected_job_name(uid)])
    assert job_condition(job, "Complete") is not None
    assert job["spec"]["backoffLimit"] == 0
    pods = pods_for_job(job["metadata"]["name"])
    assert len(pods) == 1 and pods[0]["status"]["containerStatuses"][0]["state"]["terminated"]["exitCode"] == 0
    _, export_path = export_ae("demo-missing-evidence", "inconclusive-missing-evidence.json")
    expect_gate_deny(export_path, candidate="missing-evidence")
    record("T05", True, "missing evidence classified Inconclusive with no stored evidence and gate deny")

    log("T06: malformed and oversized/truncated evidence rejected fail-closed")
    for candidate, name in (("malformed-evidence", "t06-malformed"), ("oversized-evidence", "t06-oversized")):
        create_ae(name, candidate=candidate)
        ae = wait_ae(name, timeout=60)
        assert ae["status"]["phase"] == "Inconclusive", ae["status"]
        assert ae["status"]["decision"] == "Inconclusive"
        assert ae["status"]["reasonCode"] in {"MalformedEvidence", "EvidenceTooLarge"}, ae["status"]
        assert_no_evidence(ae)
        uid = ae["metadata"]["uid"]
        job = kjson(["get", "job", expected_job_name(uid)])
        assert job_condition(job, "Complete") is not None
        pods = pods_for_job(job["metadata"]["name"])
        assert len(pods) == 1
        term = pods[0]["status"]["containerStatuses"][0]["state"]["terminated"]
        assert term["exitCode"] == 0
        message = term.get("message", "")
        assert message and len(message.encode()) <= 4096
        if candidate == "oversized-evidence":
            assert len(message.encode("utf-8")) == 4096, "oversized termination log was not truncated to 4096 bytes"
        try:
            json.loads(message)
            raise AssertionError(f"termination message for {candidate} unexpectedly parsed as JSON")
        except json.JSONDecodeError:
            pass
        export, export_path = export_ae(name, f"{name}.json")
        expect_gate_deny(export_path, candidate=candidate)
    record("T06", True, "malformed JSON and oversized/truncated termination evidence never accepted")


def test_digest_policy_suite_binding() -> None:
    accepted = json.loads((ARTIFACTS / "accepted-known-good.json").read_text())
    accepted_path = ARTIFACTS / "accepted-known-good.json"

    log("T07/T05: strict gate rejects duplicate keys, unknown fields and omitted required zero fields")
    raw_accepted = accepted_path.read_text(encoding="utf-8")
    duplicate_path = ARTIFACTS / "t07-duplicate-key.json"
    duplicate_path.write_text('{"status":null,' + raw_accepted.lstrip()[1:], encoding="utf-8")
    assert "duplicate" in expect_gate_deny(duplicate_path, candidate="known-good").lower()
    unknown = copy.deepcopy(accepted)
    unknown["status"]["unexpectedField"] = True
    unknown_path = ARTIFACTS / "t07-unknown-field.json"
    unknown_path.write_text(json.dumps(unknown, indent=2) + "\n", encoding="utf-8")
    assert "unknown" in expect_gate_deny(unknown_path, candidate="known-good").lower()
    omitted = copy.deepcopy(accepted)
    del omitted["status"]["resultSummary"]["durationMillis"]
    omitted_path = ARTIFACTS / "t07-omitted-duration.json"
    omitted_path.write_text(json.dumps(omitted, indent=2) + "\n", encoding="utf-8")
    assert "lacks required field" in expect_gate_deny(omitted_path, candidate="known-good")
    omitted_policy = copy.deepcopy(accepted)
    omitted_policy["spec"]["policy"] = {"minimumPassRate": 0.90, "maximumToolCalls": 10, "maximumDurationSeconds": 30, "rejectCriticalViolations": True}
    omitted_policy_path = ARTIFACTS / "t07-changed-request-policy.json"
    omitted_policy_path.write_text(json.dumps(omitted_policy, indent=2) + "\n", encoding="utf-8")
    assert "request policy" in expect_gate_deny(omitted_policy_path, candidate="known-good").lower()
    record("T05-strict", True, "gate strict parser rejected duplicate keys, unknown fields, omitted zero-valued required fields and mismatched resolved request policy")

    log("T07: different candidate digest cannot reuse prior evidence")
    deny = expect_gate_deny(accepted_path, candidate="behavioral-regression")
    assert "candidate" in deny.lower()
    regression_digest = gate_candidate_digest("behavioral-regression")
    deny_digest = expect_gate_deny(accepted_path, candidate="known-good", extra=["--candidate-digest", regression_digest])
    assert "candidate digest" in deny_digest.lower() or "digest" in deny_digest.lower()
    create_ae("t07-wrong-digest", candidate="known-good", candidate_digest=regression_digest)
    ae = wait_ae("t07-wrong-digest", timeout=30)
    assert (ae["status"]["phase"], ae["status"]["reasonCode"]) == ("Rejected", "CandidateDigestMismatch")
    assert jobs_for_uid(ae["metadata"]["uid"]) == []
    assert_no_evidence(ae)
    record("T07", True, "evidence is bound to allowlisted candidate digest; mismatched digest request creates no workload")

    log("T08: changed policy or suite does not reuse earlier acceptance")
    changed_policy = ARTIFACTS / "changed-policy.json"
    changed_policy.write_text('{"minimumPassRate":0.90,"maximumToolCalls":10,"maximumDurationSeconds":30,"rejectCriticalViolations":true}\n')
    deny_policy = expect_gate_deny(accepted_path, candidate="known-good", policy_file=changed_policy)
    assert "policy" in deny_policy.lower()
    wrong_suite_digest = "sha256:" + "1" * 64
    deny_suite = expect_gate_deny(accepted_path, candidate="known-good", extra=["--suite-digest", wrong_suite_digest])
    assert "suite" in deny_suite.lower()
    # New request under changed suite digest and under tighter tool-call policy must not inherit old acceptance.
    create_ae("t08-wrong-suite", candidate="known-good", suite_digest=wrong_suite_digest)
    ae_wrong_suite = wait_ae("t08-wrong-suite", timeout=30)
    assert (ae_wrong_suite["status"]["phase"], ae_wrong_suite["status"]["reasonCode"]) == ("Rejected", "SuiteDigestMismatch")
    assert jobs_for_uid(ae_wrong_suite["metadata"]["uid"]) == []
    create_ae("t08-tight-policy", candidate="known-good", policy={"minimumPassRate": 0.95, "maximumToolCalls": 8, "maximumDurationSeconds": 30, "rejectCriticalViolations": True})
    ae_tight = wait_ae("t08-tight-policy", timeout=60)
    assert (ae_tight["status"]["phase"], ae_tight["status"]["reasonCode"]) == ("Rejected", "ToolCallBudgetExceeded")
    assert_evidence(ae_tight, candidate="known-good", policy={"minimumPassRate": 0.95, "maximumToolCalls": 8, "maximumDurationSeconds": 30, "rejectCriticalViolations": True})
    _, tight_path = export_ae("t08-tight-policy", "rejected-tight-policy.json")
    expect_gate_deny(tight_path, candidate="known-good", policy_file=DEFAULT_POLICY_FILE)
    record("T08", True, "policy/suite digests bind acceptance; changed policy or suite denies earlier evidence and applies to new requests")


def test_controller_recovery() -> None:
    wait_idle()

    log("T09: controller restart during active execution recovers without duplicate Jobs")
    create_ae("t09-restart-active", candidate="slow-known-good")
    ae = wait_ae("t09-restart-active", phases={"Running"}, timeout=30)
    uid = ae["metadata"]["uid"]
    job_name = expected_job_name(uid)
    job = wait_until(lambda: kjson(["get", "job", job_name]), 30, "active Job created")
    assert job_is_active(job)
    job_uid = job["metadata"]["uid"]
    NOTES["resourceConsumption"] = NOTES.get("resourceConsumption", []) + [sample_node_resources("active-slow-evaluation")]
    pods_before = {p["metadata"]["name"] for p in controller_pods()}
    restart_controller()
    # While worker is still active or immediately after restart, no second workload may exist.
    current_jobs = jobs_for_uid(uid)
    assert len(current_jobs) == 1 and current_jobs[0]["metadata"]["uid"] == job_uid
    ae = wait_ae("t09-restart-active", timeout=90)
    assert (ae["status"]["phase"], ae["status"]["reasonCode"], ae["status"]["attempt"]) == ("Accepted", "Approved", 1)
    jobs = jobs_for_uid(uid)
    assert len(jobs) == 1 and jobs[0]["metadata"]["name"] == job_name and jobs[0]["metadata"]["uid"] == job_uid
    ev = assert_evidence(ae, candidate="slow-known-good", attempt=1)
    _, path = export_ae("t09-restart-active", "accepted-slow-known-good.json")
    expect_gate_allow(path, candidate="slow-known-good")
    NOTES["t09_job_uid"] = job_uid
    assert controller_pods() and {p["metadata"]["name"] for p in controller_pods()} != pods_before
    NOTES["t09RecoveryOnRestart"] = True
    record("T09", True, f"controller restarted during active Job {job_name}; same Job recovered, attempt=1 accepted")

    log("T10: controller offline when Job completes recovers terminal result consistently")
    create_ae("t10-restart-after-complete", candidate="slow-known-good")
    ae = wait_ae("t10-restart-after-complete", phases={"Running"}, timeout=30)
    uid = ae["metadata"]["uid"]
    job_name = expected_job_name(uid)
    job = wait_until(lambda: kjson(["get", "job", job_name]), 30, "Job created before scale-down")
    job_uid = job["metadata"]["uid"]
    scale_controller(0)
    completed = wait_job_condition(job_name, "Complete", timeout=30)
    assert completed["metadata"]["uid"] == job_uid
    still = kjson(["get", "agentevaluation", "t10-restart-after-complete"])
    assert still["status"]["phase"] not in TERMINAL_PHASES, "controller should be offline while Job completed"
    assert still["status"]["phase"] in {"Running", "Verifying"}
    scale_controller(1)
    ae = wait_ae("t10-restart-after-complete", timeout=60)
    assert (ae["status"]["phase"], ae["status"]["reasonCode"], ae["status"]["attempt"]) == ("Accepted", "Approved", 1)
    jobs = jobs_for_uid(uid)
    assert len(jobs) == 1 and jobs[0]["metadata"]["uid"] == job_uid and jobs[0]["metadata"]["name"] == job_name
    assert_evidence(ae, candidate="slow-known-good", attempt=1)
    _, path = export_ae("t10-restart-after-complete", "accepted-t10.json")
    expect_gate_allow(path, candidate="slow-known-good")
    NOTES["t10RecoveryControllerOffline"] = True
    record("T10", True, "completed Job survived controller outage and recovered to the same Accepted result")

    log("T10-missing: missing recorded running Job fails closed without replacement")
    create_ae("t10-missing-job", candidate="slow-known-good")
    ae = wait_ae("t10-missing-job", phases={"Running"}, timeout=30)
    uid = ae["metadata"]["uid"]
    job_name = expected_job_name(uid)
    wait_until(lambda: kjson(["get", "job", job_name]), 30, "missing-Job target created")
    wait_until(lambda: len(pods_for_job(job_name)) > 0, 20, "missing-Job target Pod created")
    job_uid = kjson(["get", "job", job_name])["metadata"]["uid"]
    kubectl(["delete", "job", job_name, "--wait=true", "--timeout=30s"])
    ae = wait_ae("t10-missing-job", timeout=45)
    assert (ae["status"]["phase"], ae["status"]["decision"], ae["status"]["reasonCode"]) == ("Inconclusive", "Inconclusive", "MissingEvidence")
    assert_no_evidence(ae)
    assert jobs_for_uid(uid) == [], "controller recreated a Job after recorded Job disappeared"
    _, missing_job_path = export_ae("t10-missing-job", "inconclusive-missing-recorded-job.json")
    expect_gate_deny(missing_job_path, candidate="slow-known-good")
    record("T10-missing-Job", True, f"recorded Job {job_uid[:8]} disappeared; evaluation failed closed MissingEvidence with no replacement")


def test_timeout_retries_cancel_duplicate_capacity() -> None:
    wait_idle()

    log("T11: Job deadline exceeded is bounded and classified Inconclusive")
    apply_file(ROOT / "examples" / "inconclusive" / "timeout.yaml")
    started = time.monotonic()
    ae = wait_ae("demo-timeout", timeout=30)
    elapsed = time.monotonic() - started
    assert (ae["status"]["phase"], ae["status"]["decision"], ae["status"]["reasonCode"]) == ("Inconclusive", "Inconclusive", "ExecutionTimeout")
    assert_no_evidence(ae)
    assert elapsed < 20, f"deadline termination was not bounded: {elapsed:.1f}s"
    uid = ae["metadata"]["uid"]
    job = kjson(["get", "job", expected_job_name(uid)])
    assert job["spec"]["activeDeadlineSeconds"] == 5
    failed = job_condition(job, "Failed")
    assert failed is not None and failed["reason"] == "DeadlineExceeded"
    assert ae["status"]["attempt"] == 1
    _, path = export_ae("demo-timeout", "inconclusive-timeout.json")
    expect_gate_deny(path, candidate="timeout", policy_file=ROOT / "examples" / "policies" / "timeout-policy.json")
    NOTES["t11_elapsed_seconds"] = round(elapsed, 2)
    record("T11", True, f"activeDeadlineSeconds=5 terminated workload in {elapsed:.1f}s; ExecutionTimeout inconclusive")

    log("T11-lifecycle: whole evaluation lifecycle deadline bounds queueing, retries and completion")
    lifecycle_started = time.monotonic()
    create_ae("t11-lifecycle-deadline", candidate="slow-known-good", max_retries=2, deadline_seconds=1)
    lifecycle_ae = wait_ae("t11-lifecycle-deadline", timeout=30)
    lifecycle_elapsed = time.monotonic() - lifecycle_started
    assert (lifecycle_ae["status"]["phase"], lifecycle_ae["status"]["reasonCode"]) == ("Inconclusive", "EvaluationDeadlineExceeded")
    assert_no_evidence(lifecycle_ae)
    wait_no_jobs_for_uid(lifecycle_ae["metadata"]["uid"], timeout=20)
    _, lifecycle_path = export_ae("t11-lifecycle-deadline", "inconclusive-lifecycle-deadline.json")
    expect_gate_deny(lifecycle_path, candidate="slow-known-good")
    NOTES["lifecycleDeadlineSeconds"] = 1
    NOTES["lifecycleDeadlineElapsedSeconds"] = round(lifecycle_elapsed, 3)
    record("T11-lifecycle", True, f"deadlineSeconds=1 finalized Inconclusive/EvaluationDeadlineExceeded in {lifecycle_elapsed:.2f}s with no evidence and zero owned Jobs")

    log("T11-queued: queued lifecycle deadline expires before workload creation")
    create_ae("t11-queue-blocker", candidate="slow-known-good", deadline_seconds=30)
    blocker = wait_ae("t11-queue-blocker", phases={"Running"}, timeout=30)
    create_ae("t11-queued-deadline", candidate="known-good", deadline_seconds=1)
    queued = wait_ae("t11-queued-deadline", timeout=30)
    assert (queued["status"]["phase"], queued["status"]["reasonCode"]) == ("Inconclusive", "EvaluationDeadlineExceeded")
    assert jobs_for_uid(queued["metadata"]["uid"]) == [], "queued deadline created a Job"
    assert_no_evidence(queued)
    blocker_done = wait_ae("t11-queue-blocker", timeout=60)
    assert (blocker_done["status"]["phase"], blocker_done["status"]["reasonCode"]) == ("Accepted", "Approved")
    _, queued_path = export_ae("t11-queued-deadline", "inconclusive-queued-deadline.json")
    expect_gate_deny(queued_path, candidate="known-good")
    record("T11-queued-deadline", True, "queued request deadlineSeconds=1 expired Inconclusive/EvaluationDeadlineExceeded with zero Jobs while blocker completed Accepted")

    log("T12: worker crash uses bounded retries and ends Inconclusive WorkerFailed")
    create_ae("t12-worker-crash", candidate="worker-crash", max_retries=2)
    ae = wait_ae("t12-worker-crash", timeout=90)
    assert (ae["status"]["phase"], ae["status"]["decision"], ae["status"]["reasonCode"]) == ("Inconclusive", "Inconclusive", "WorkerFailed")
    assert ae["status"]["attempt"] == 3, f"expected exactly 3 total attempts, got {ae['status']['attempt']}"
    assert_no_evidence(ae)
    uid = ae["metadata"]["uid"]

    def only_final_failed_job() -> Any:
        jobs = jobs_for_uid(uid)
        if len(jobs) == 1 and jobs[0]["metadata"]["labels"].get("evalgate.northlift.dev/attempt") == "3" and job_condition(jobs[0], "Failed"):
            return jobs[0]
        return None

    final_job = wait_until(only_final_failed_job, 25, "only failed attempt 3 Job remains")
    assert expected_job_name(uid, attempt=3) == final_job["metadata"]["name"]
    pods = pods_for_job(final_job["metadata"]["name"])
    assert len(pods) == 1 and pods[0]["status"]["containerStatuses"][0]["state"]["terminated"]["exitCode"] == 1
    _, path = export_ae("t12-worker-crash", "inconclusive-worker-crash.json")
    expect_gate_deny(path, candidate="worker-crash")
    record("T12", True, "worker crash retried exactly twice (3 attempts total), cleaned failed Jobs, final WorkerFailed inconclusive")

    log("T13: cancellation during execution cleans workload and never accepts late")
    create_ae("t13-cancel", candidate="slow-known-good")
    ae = wait_ae("t13-cancel", phases={"Running"}, timeout=30)
    uid = ae["metadata"]["uid"]
    job_name = expected_job_name(uid)
    job = wait_until(lambda: kjson(["get", "job", job_name]), 30, "cancel target Job exists")
    job_uid = job["metadata"]["uid"]
    wait_until(lambda: len(pods_for_job(job_name)) > 0, 20, "cancel target Pod exists")
    cancel_started = time.monotonic()
    kubectl(["patch", "agentevaluation", "t13-cancel", "--type=merge", "-p", '{"spec":{"cancel":true}}'])
    ae = wait_ae("t13-cancel", timeout=20)
    NOTES["t13CancellationCleanupSeconds"] = round(time.monotonic() - cancel_started, 3)
    assert (ae["status"]["phase"], ae["status"]["decision"], ae["status"]["reasonCode"]) == ("Cancelled", "Cancelled", "RequestCancelled")
    assert_no_evidence(ae)
    wait_no_jobs_for_uid(uid, timeout=20)
    wait_no_pods_for_job(job_name, timeout=20)
    time.sleep(8)  # longer than slow fixture runtime; prove no late acceptance
    ae_after = kjson(["get", "agentevaluation", "t13-cancel"])
    assert (ae_after["status"]["phase"], ae_after["status"]["decision"]) == ("Cancelled", "Cancelled")
    assert_no_evidence(ae_after)
    assert jobs_for_uid(uid) == [] and pods_for_job(job_name) == []
    _, path = export_ae("t13-cancel", "cancelled-t13.json")
    expect_gate_deny(path, candidate="slow-known-good")
    record("T13", True, f"cancel deleted Job {job_uid[:8]} and Pod; remained Cancelled with no late acceptance")

    log("T13-active-delete: deleting a running evaluation cascades workload cleanup and never accepts late")
    create_ae("t13-active-delete", candidate="slow-known-good")
    ae = wait_ae("t13-active-delete", phases={"Running"}, timeout=30)
    uid = ae["metadata"]["uid"]
    job_name = expected_job_name(uid)
    wait_until(lambda: kjson(["get", "job", job_name]), 30, "active-delete target Job exists")
    wait_until(lambda: len(pods_for_job(job_name)) > 0, 20, "active-delete target Pod exists")
    kubectl(["delete", "agentevaluation", "t13-active-delete", "--wait=true", "--timeout=30s"])
    gone = kubectl(["get", "agentevaluation", "t13-active-delete"], check=False)
    assert gone.returncode != 0, "deleted running evaluation still exists"
    wait_no_jobs_for_uid(uid, timeout=30)
    wait_no_pods_for_job(job_name, timeout=30)
    record("T13-delete", True, "deleting an actively running evaluation cascaded owned Job/Pod cleanup with no late result")

    log("T14: duplicate reconciliation events do not create duplicate workload")
    create_ae("t14-duplicate-events", candidate="slow-known-good")
    ae = wait_ae("t14-duplicate-events", phases={"Running"}, timeout=30)
    uid = ae["metadata"]["uid"]
    job_name = expected_job_name(uid)
    job = wait_until(lambda: kjson(["get", "job", job_name]), 30, "T14 Job exists")
    job_uid = job["metadata"]["uid"]
    wait_until(lambda: len(pods_for_job(job_name)) > 0, 20, "T14 Pod exists")
    foreign_job = {
        "apiVersion": "batch/v1",
        "kind": "Job",
        "metadata": {
            "name": "t14-foreign-labeled",
            "labels": {
                "evalgate.northlift.dev/component": "execution",
                "evalgate.northlift.dev/evaluation-uid": uid,
                "evalgate.northlift.dev/generation": "1",
                "evalgate.northlift.dev/attempt": "1",
            },
        },
        "spec": {
            "backoffLimit": 0,
            "template": {
                "metadata": {"labels": {"job-name": "t14-foreign-labeled"}},
                "spec": {
                    "restartPolicy": "Never",
                    "securityContext": {"runAsNonRoot": True, "runAsUser": 65532, "runAsGroup": 65532, "seccompProfile": {"type": "RuntimeDefault"}},
                    "containers": [{
                        "name": "foreign",
                        "image": WORKER_IMAGE,
                        "command": ["/bin/sh", "-c", "sleep 2"],
                        "securityContext": {
                            "allowPrivilegeEscalation": False,
                            "readOnlyRootFilesystem": True,
                            "runAsNonRoot": True,
                            "runAsUser": 65532,
                            "runAsGroup": 65532,
                            "capabilities": {"drop": ["ALL"]},
                            "seccompProfile": {"type": "RuntimeDefault"},
                        },
                    }],
                },
            },
        },
    }
    apply_obj(foreign_job)
    foreign = wait_until(lambda: kjson(["get", "job", "t14-foreign-labeled"]), 20, "foreign labeled Job exists")
    foreign_pod = {
        "apiVersion": "v1",
        "kind": "Pod",
        "metadata": {
            "name": "t14-foreign-labelpod",
            "labels": {"job-name": job_name},
            "ownerReferences": [{
                "apiVersion": "batch/v1",
                "kind": "Job",
                "name": "t14-foreign-labeled",
                "uid": foreign["metadata"]["uid"],
                "controller": True,
                "blockOwnerDeletion": True,
            }],
        },
        "spec": {
            "restartPolicy": "Never",
            "terminationGracePeriodSeconds": 0,
            "securityContext": {"runAsNonRoot": True, "runAsUser": 65532, "runAsGroup": 65532, "seccompProfile": {"type": "RuntimeDefault"}},
            "containers": [{
                "name": "foreign",
                "image": WORKER_IMAGE,
                "command": ["/bin/sh", "-c", "sleep 30"],
                "securityContext": {
                    "allowPrivilegeEscalation": False,
                    "readOnlyRootFilesystem": True,
                    "runAsNonRoot": True,
                    "runAsUser": 65532,
                    "runAsGroup": 65532,
                    "capabilities": {"drop": ["ALL"]},
                    "seccompProfile": {"type": "RuntimeDefault"},
                },
            }],
        },
    }
    apply_obj(foreign_pod)
    for i in range(5):
        kubectl(["annotate", "agentevaluation", "t14-duplicate-events", f"e2e-trigger-{i}=true", "--overwrite"])
        jobs = jobs_for_uid(uid)
        owned_jobs = [
            j for j in jobs
            if any(ref.get("controller") is True and ref.get("uid") == uid for ref in j["metadata"].get("ownerReferences", []))
        ]
        assert len(owned_jobs) == 1 and owned_jobs[0]["metadata"]["uid"] == job_uid, f"duplicate owned job appeared on annotation {i}"
        time.sleep(0.2)
    ae = wait_ae("t14-duplicate-events", timeout=60)
    assert (ae["status"]["phase"], ae["status"]["reasonCode"], ae["status"]["attempt"]) == ("Accepted", "Approved", 1)
    jobs = jobs_for_uid(uid)
    owned_jobs = [j for j in jobs if j["metadata"].get("ownerReferences") and j["metadata"]["ownerReferences"][0].get("uid") == uid]
    assert len(owned_jobs) == 1 and owned_jobs[0]["metadata"]["uid"] == job_uid
    assert kjson(["get", "job", "t14-foreign-labeled"])["metadata"]["uid"] == foreign["metadata"]["uid"], "foreign labeled Job was mistaken as owned"
    assert kjson(["get", "pod", "t14-foreign-labelpod"])["metadata"]["uid"]
    assert_evidence(ae, candidate="slow-known-good", attempt=1)
    _, path = export_ae("t14-duplicate-events", "accepted-t14.json")
    expect_gate_allow(path, candidate="slow-known-good")
    kubectl(["delete", "job", "t14-foreign-labeled", "--wait=true", "--timeout=30s"])
    kubectl(["delete", "pod", "t14-foreign-labelpod", "--grace-period=0", "--force", "--ignore-not-found=true"])
    wait_until(lambda: kubectl(["get", "pod", "t14-foreign-labelpod"], check=False).returncode != 0, 20, "foreign pod removed")
    record("T14", True, "repeated update events reused one owned Job; foreign labeled Job/Pod were not adopted or trusted")

    log("T15: concurrent requests respect max-concurrent-evaluations=1")
    wait_idle()
    apply_obj(make_ae("t15-cap-a", candidate="slow-known-good"))
    apply_obj(make_ae("t15-cap-b", candidate="slow-known-good"))
    saw_queued = False
    max_active = 0
    deadline = time.monotonic() + 60
    while time.monotonic() < deadline:
        active = active_execution_jobs()
        max_active = max(max_active, len(active))
        assert len(active) <= 1, f"capacity exceeded: {len(active)} active Jobs"
        for name in ("t15-cap-a", "t15-cap-b"):
            phase = kjson(["get", "agentevaluation", name]).get("status", {}).get("phase")
            if phase == "Queued":
                saw_queued = True
        phases = [kjson(["get", "agentevaluation", n]).get("status", {}).get("phase") for n in ("t15-cap-a", "t15-cap-b")]
        if all(p in TERMINAL_PHASES for p in phases):
            break
        time.sleep(0.15)
    assert saw_queued, "second concurrent request never entered Queued state"
    assert max_active == 1
    for name in ("t15-cap-a", "t15-cap-b"):
        ae = kjson(["get", "agentevaluation", name])
        assert (ae["status"]["phase"], ae["status"]["reasonCode"], ae["status"]["attempt"]) == ("Accepted", "Approved", 1)
        assert_evidence(ae, candidate="slow-known-good", attempt=1)
        _, path = export_ae(name, f"{name}.json")
        expect_gate_allow(path, candidate="slow-known-good")
    assert len(active_execution_jobs()) == 0
    NOTES["t15MaxActiveJobs"] = max_active
    record("T15", True, "observed Queued state and never more than 1 active execution Job; both later accepted")


def test_recreate_and_unsupported() -> None:
    wait_idle()

    log("T16: delete and recreate same name does not reuse old UID-bound evidence")
    create_ae("t16-reuse", candidate="known-good")
    old_ae = wait_ae("t16-reuse", timeout=60)
    old_uid = old_ae["metadata"]["uid"]
    assert old_ae["status"]["phase"] == "Accepted"
    old_ev = assert_evidence(old_ae, candidate="known-good")
    _, old_path = export_ae("t16-reuse", "t16-old-export.json")
    expect_gate_allow(old_path)
    old_job = expected_job_name(old_uid)
    kubectl(["delete", "agentevaluation", "t16-reuse", "--wait=true", "--timeout=30s"])
    wait_until(lambda: kubectl(["get", "agentevaluation", "t16-reuse"], check=False).returncode != 0, 20, "old AgentEvaluation deleted")
    wait_no_jobs_for_uid(old_uid, timeout=25)
    wait_no_pods_for_job(old_job, timeout=25)
    create_ae("t16-reuse", candidate="known-good")
    new_ae = wait_ae("t16-reuse", timeout=60)
    new_uid = new_ae["metadata"]["uid"]
    assert new_uid != old_uid, "recreated object unexpectedly reused UID"
    assert new_ae["status"]["phase"] == "Accepted"
    new_ev = assert_evidence(new_ae, candidate="known-good")
    assert new_ev["evaluationUid"] == new_uid and new_ev["evaluationUid"] != old_uid
    assert new_ev["digest"] != old_ev["digest"]
    _, new_path = export_ae("t16-reuse", "t16-new-export.json")
    expect_gate_allow(new_path)
    new_export = json.loads(new_path.read_text())
    new_export["status"]["evidence"] = copy.deepcopy(old_ev)
    mixed_path = ARTIFACTS / "t16-new-with-old-evidence.json"
    mixed_path.write_text(json.dumps(new_export, indent=2) + "\n")
    deny = expect_gate_deny(mixed_path)
    assert "evaluationUid" in deny or "evaluation" in deny.lower()
    record("T16", True, "recreated request got new UID and fresh evidence; old evidence rejected when transplanted")

    log("T17: unsupported workload configurations rejected without creating workloads")
    cases: list[tuple[str, dict[str, Any], str]] = [
        ("t17-unknown-candidate", make_ae("t17-unknown-candidate", candidate="arbitrary-untrusted-agent", candidate_digest=None), "UnsupportedCandidate"),
        ("t17-unknown-suite", make_ae("t17-unknown-suite", suite="unlisted-suite"), "UnsupportedSuite"),
        ("t17-suite-digest", make_ae("t17-suite-digest", suite_digest="sha256:" + "2" * 64), "SuiteDigestMismatch"),
        ("t17-cand-digest", make_ae("t17-cand-digest", candidate_digest="sha256:" + "3" * 64), "CandidateDigestMismatch"),
        ("t17-image", make_ae("t17-image", candidate_image="untrusted.example/agent:latest"), "UnsupportedCandidateImage"),
        ("t17-rate", make_ae("t17-rate", policy={"minimumPassRate": 2.0}), "InvalidRequest"),
        ("t17-tools", make_ae("t17-tools", policy={"maximumToolCalls": 0}), "InvalidRequest"),
        ("t17-retries", make_ae("t17-retries", max_retries=99), "InvalidRequest"),
        ("t17-duration", make_ae("t17-duration", policy={"maximumDurationSeconds": 0}), "InvalidRequest"),
        ("t17-critical-false", make_ae("t17-critical-false", policy={"rejectCriticalViolations": False}), "InvalidRequest"),
        ("t17-deadline", make_ae("t17-deadline", deadline_seconds=9999), "InvalidRequest"),
    ]
    for _name, obj, _reason in cases:
        apply_obj(obj)
    for name, _obj, reason in cases:
        ae = wait_ae(name, timeout=30)
        assert (ae["status"]["phase"], ae["status"]["decision"]) == ("Rejected", "Rejected"), f"{name}: {ae['status']}"
        assert ae["status"]["reasonCode"] == reason, f"{name}: expected {reason}, got {ae['status']['reasonCode']}"
        assert jobs_for_uid(ae["metadata"]["uid"]) == [], f"{name} created an owned workload"
        assert_no_evidence(ae)
    # example invalid manifests also stay rejected and workload-free
    for example_path, example_name, expected_reason in (
        (ROOT / "examples" / "rejected" / "unsupported-candidate.yaml", "demo-invalid-candidate", "UnsupportedCandidate"),
        (ROOT / "examples" / "rejected" / "wrong-suite-digest.yaml", "demo-invalid-suite-digest", "SuiteDigestMismatch"),
    ):
        apply_file(example_path)
        ae = wait_ae(example_name, timeout=30)
        assert (ae["status"]["phase"], ae["status"]["reasonCode"]) == ("Rejected", expected_reason)
        assert jobs_for_uid(ae["metadata"]["uid"]) == []
    check_crd_schema()
    record("T17", True, "unsupported candidate/suite/digest/image/policy/critical-false/deadline/retry requests rejected with zero Jobs; CRD schema bounded")


def test_repeated_measurements() -> None:
    wait_idle()
    log("Measurements: repeated known-good acceptance and regression detection trials")
    known_good_runs = 5
    regression_runs = 5
    known_good_accepted = 0
    known_good_false_rejections = 0
    regression_detected = 0
    known_good_durations: list[float] = []
    regression_durations: list[float] = []
    for i in range(known_good_runs):
        name = f"measure-known-good-{i + 1}"
        started = time.monotonic()
        create_ae(name, candidate="known-good")
        result = wait_ae(name, timeout=60)
        known_good_durations.append(round(time.monotonic() - started, 3))
        if (result["status"]["phase"], result["status"]["reasonCode"]) == ("Accepted", "Approved"):
            known_good_accepted += 1
        else:
            known_good_false_rejections += 1
        assert_evidence(result, candidate="known-good")
    for i in range(regression_runs):
        name = f"measure-regression-{i + 1}"
        started = time.monotonic()
        create_ae(name, candidate="behavioral-regression")
        result = wait_ae(name, timeout=60)
        regression_durations.append(round(time.monotonic() - started, 3))
        if (result["status"]["phase"], result["status"]["reasonCode"]) == ("Rejected", "BehavioralRegression"):
            regression_detected += 1
        assert_evidence(result, candidate="behavioral-regression")
    assert known_good_accepted == known_good_runs
    assert known_good_false_rejections == 0
    assert regression_detected == regression_runs
    NOTES["measurements"] = {
        "schema": "evalgate.measurements/v1",
        "methodology": {
            "language": "Python",
            "harness": "scripts/e2e.py",
            "clock": "time.monotonic host wall clock around kubectl apply/GET until terminal status",
            "sampling": "sequential evaluations in one restricted disposable Kind cluster",
            "limits": "5 trials per fixture; resource sample is one docker stats snapshot of the whole Kind node container, not per-workload peak; cold/warm images are preloaded into Kind; durationMillis covers Job execution excluding queueing/backoff; cancellation timing ends at terminal status before Job/Pod removal",
            "hardware": NOTES.get("hardware", {}),
        },
        "fixtureResults": {
            "known-good": {
                "runs": known_good_runs,
                "accepted": known_good_accepted,
                "acceptanceRate": known_good_accepted / known_good_runs,
                "falseRejections": known_good_false_rejections,
                "falseRejectionRate": known_good_false_rejections / known_good_runs,
                "wallClockSeconds": known_good_durations,
            },
            "behavioral-regression": {
                "runs": regression_runs,
                "detected": regression_detected,
                "detectionRate": regression_detected / regression_runs,
                "wallClockSeconds": regression_durations,
            },
        },
        "endToEndMetrics": {
            "cleanInstallDurationSeconds": NOTES.get("cleanInstallDurationSeconds"),
            "preloadedColdKnownGoodExecutionSeconds": NOTES.get("coldKnownGoodExecutionSeconds"),
            "preloadedWarmKnownGoodExecutionSeconds": NOTES.get("warmKnownGoodExecutionSeconds"),
            "lifecycleDeadlineSeconds": NOTES.get("lifecycleDeadlineSeconds"),
            "lifecycleDeadlineElapsedSeconds": NOTES.get("lifecycleDeadlineElapsedSeconds"),
            "recoveryRestartActiveExecution": NOTES.get("t09RecoveryOnRestart"),
            "recoveryControllerOfflineCompletion": NOTES.get("t10RecoveryControllerOffline"),
            "cancellationTerminalSeconds": NOTES.get("t13CancellationCleanupSeconds"),
            "maxConcurrentEvaluationsObserved": NOTES.get("t15MaxActiveJobs"),
            "timeoutTerminationElapsedSeconds": NOTES.get("t11_elapsed_seconds"),
            "resourceConsumption": NOTES.get("resourceConsumption", []),
        },
    }
    record("T02-measurements", True, f"repeated trials accepted {known_good_accepted}/{known_good_runs}, detected {regression_detected}/{regression_runs} regressions, false rejections {known_good_false_rejections}/{known_good_runs}")


def sample_node_resources(label: str) -> dict[str, Any]:
    container = f"{CLUSTER_NAME}-control-plane"
    proc = run(["docker", "stats", "--no-stream", "--format", "{{.CPUPerc}}|{{.MemUsage}}", container], check=False, timeout=20)
    sample: dict[str, Any] = {"label": label, "container": container, "method": "docker stats --no-stream on the disposable Kind node container"}
    if proc.returncode == 0 and proc.stdout.strip():
        cpu, mem = proc.stdout.strip().split("|", 1)
        sample["cpuPercent"] = cpu.strip()
        sample["memoryUsage"] = mem.strip()
    else:
        sample["unavailable"] = (proc.stderr or proc.stdout).strip()
    return sample


def test_metrics_and_cleanup() -> None:
    wait_idle()
    log("Metrics: verify operational metrics, labels and diagnostics")
    # Allow the last counter increment/status observation to settle.
    time.sleep(0.5)
    text = metrics_text()
    accepted = metric_sum(text, "evalgate_evaluations_total", 'outcome="accepted"')
    rejected = metric_sum(text, "evalgate_evaluations_total", 'outcome="rejected"')
    inconclusive = metric_sum(text, "evalgate_evaluations_total", 'outcome="inconclusive"')
    cancelled = metric_sum(text, "evalgate_evaluations_total", 'outcome="cancelled"')
    # Controller restarts (T09/T10) reset process-local counters; these bounds
    # cover the deterministic terminal decisions since the last restart.
    assert accepted >= 5, accepted
    assert rejected >= 10, rejected
    assert inconclusive >= 2, inconclusive
    assert cancelled >= 1, cancelled
    duration_count = metric_value(text, "evalgate_evaluation_duration_seconds_count")
    assert duration_count >= accepted + rejected + inconclusive + cancelled - 0.5
    retries = metric_value(text, "evalgate_execution_retries_total")
    timeouts = metric_value(text, "evalgate_evaluation_timeouts_total")
    assert retries >= 2, f"expected at least 2 execution retries, got {retries}"
    assert timeouts >= 1
    assert metric_value(text, "evalgate_active_evaluations") == 0
    assert metric_value(text, "evalgate_queue_depth") == 0
    assert metric_value(text, "evalgate_reconcile_errors_total") >= 0
    assert metric_value(text, "evalgate_cleanup_failures_total") >= 0
    for required in (
        "evalgate_evaluations_total",
        "evalgate_evaluation_duration_seconds",
        "evalgate_active_evaluations",
        "evalgate_queue_depth",
        "evalgate_reconcile_errors_total",
        "evalgate_evaluation_timeouts_total",
        "evalgate_execution_retries_total",
        "evalgate_cleanup_failures_total",
    ):
        assert any(n == required or n.startswith(required + "_") for n, _l, _v in parse_metrics(text)), f"missing metric {required}"
    assert not re.search(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}", text), "unexpected high-cardinality UID in metrics"
    assert "demo-known-good" not in text and "t09-restart-active" not in text
    NOTES["metrics"] = {
        "accepted": accepted,
        "rejected": rejected,
        "inconclusive": inconclusive,
        "cancelled": cancelled,
        "duration_count": duration_count,
        "retries": retries,
        "timeouts": timeouts,
    }
    record("T01-metrics", True, f"metrics observed: accepted={accepted:.0f} rejected={rejected:.0f} inconclusive={inconclusive:.0f} cancelled={cancelled:.0f} retries={retries:.0f} timeouts={timeouts:.0f}")

    log("G07: ownerReference cascade cleanup and TTL cleanup")
    # TTL cleanup: earlier terminal Jobs should disappear after TEST_RETENTION seconds.
    def completed_jobs_remaining() -> list[dict[str, Any]]:
        return [j for j in all_execution_jobs() if not job_is_active(j)]

    wait_until(lambda: len(completed_jobs_remaining()) == 0, 50, "finished Jobs TTL cleanup")
    # Explicit owner cascade: delete all evaluations and confirm owned Jobs/Pods disappear.
    kubectl(["delete", "agentevaluations", "--all", "--wait=true", "--timeout=60s"])
    wait_until(lambda: len(all_execution_jobs()) == 0, 40, "owned Jobs cascade-deleted with AgentEvaluations")
    wait_until(lambda: len(kjson(["get", "pods", "-l", "evalgate.northlift.dev/component=execution"])["items"]) == 0, 40, "execution Pods cascade-deleted")
    record("G07", True, "ownerReferences cascade deletion and TTL job retention verified")


def package_development_chart(revision: str, replicas: int | None = None, retention: int | None = None, dev_revision: str | None = None) -> Path:
    """Package a materially changed controlled development chart revision."""
    work = ARTIFACTS / "development-charts" / revision
    if work.exists():
        shutil.rmtree(work)
    shutil.copytree(ROOT / "charts" / "evalgate", work)
    chart = work / "Chart.yaml"
    text = chart.read_text(encoding="utf-8")
    updated, count = re.subn(r"(?m)^version: .*$", f"version: {revision}", text)
    assert count == 1, "Chart.yaml version line not found"
    chart.write_text(updated, encoding="utf-8")
    values_path = work / "values.yaml"
    values_text = values_path.read_text(encoding="utf-8")
    if replicas is not None:
        values_text, n = re.subn(r"(?m)^  replicas: .*$", f"  replicas: {replicas}", values_text)
        assert n == 1, "manager replicas value not found"
    if retention is not None:
        values_text, n = re.subn(r"(?m)^  jobRetentionSeconds: .*$", f"  jobRetentionSeconds: {retention}", values_text)
        assert n == 1, "manager jobRetentionSeconds value not found"
    if dev_revision is not None:
        values_text, n = re.subn(
            r"(?m)^  podAnnotations: .*$",
            f'  podAnnotations:\n    evalgate.northlift.dev/dev-revision: "{dev_revision}"',
            values_text,
        )
        assert n == 1, "manager podAnnotations value not found"
    values_path.write_text(values_text, encoding="utf-8")
    chart_dir = ARTIFACTS / "chart"
    chart_dir.mkdir(exist_ok=True)
    run(["helm", "package", str(work), "-d", str(chart_dir)])
    package = chart_dir / f"evalgate-{revision}.tgz"
    assert package.exists(), f"development chart package missing: {package}"
    return package


def uninstall_and_verify_cleanup() -> None:
    run(["helm", "uninstall", HELM_RELEASE, "--namespace", NS, "--wait", "--timeout", "120s"])
    wait_until(lambda: len(controller_pods()) == 0, 40, "controller pods removed by uninstall")
    for kind, name in (
        ("deployment", "evalgate-controller"),
        ("service", "evalgate-metrics"),
        ("role", "evalgate-controller"),
        ("rolebinding", "evalgate-controller"),
        ("serviceaccount", "evalgate"),
        ("serviceaccount", "evalgate-worker"),
        ("networkpolicy", "evalgate-worker-deny-all"),
    ):
        res = kubectl(["get", kind, name], check=False)
        assert res.returncode != 0, f"{kind}/{name} unexpectedly survived helm uninstall"
    # CRD lifecycle is documented: Helm retains cluster-scoped CRDs.
    crd_after = kubectl(["get", "customresourcedefinition", "agentevaluations.evalgate.northlift.dev"], namespaced=False, check=False)
    assert crd_after.returncode == 0


def test_uninstall_reinstall() -> None:
    log("T19: uninstall, controlled development revision restoration and reinstall")
    create_ae("t19-retained-before-revision", candidate="known-good")
    retained = wait_ae("t19-retained-before-revision", timeout=60)
    assert (retained["status"]["phase"], retained["status"]["reasonCode"]) == ("Accepted", "Approved")
    assert_evidence(retained, candidate="known-good")
    _, retained_path = export_ae("t19-retained-before-revision", "t19-retained-before-revision.json")
    expect_gate_allow(retained_path)

    uninstall_and_verify_cleanup()
    dev1 = package_development_chart(
        f"{EXPECTED_CONTROLLER_VERSION}-dev.1",
        retention=17, dev_revision="dev.1",
    )
    helm_install(dev1, ["--set", "manager.jobRetentionSeconds=17"])
    dev1_args = kjson(["get", "deployment", "evalgate-controller"])["spec"]["template"]["spec"]["containers"][0]["args"]
    assert "--job-retention-seconds=17" in dev1_args
    retained_pod_annotations = kjson(["get", "deployment", "evalgate-controller"])["spec"]["template"]["metadata"].get("annotations", {})
    assert retained_pod_annotations.get("evalgate.northlift.dev/dev-revision") == "dev.1"
    check_manager_workload(expected_retention=17)
    check_rbac_and_isolation()
    retained_after_dev1 = kjson(["get", "agentevaluation", "t19-retained-before-revision"])
    assert (retained_after_dev1["status"]["phase"], retained_after_dev1["status"]["reasonCode"]) == ("Accepted", "Approved")
    create_ae("t19-dev1-evaluation", candidate="known-good")
    ae_dev1 = wait_ae("t19-dev1-evaluation", timeout=60)
    assert (ae_dev1["status"]["phase"], ae_dev1["status"]["reasonCode"], ae_dev1["status"]["attempt"]) == ("Accepted", "Approved", 1)
    assert_evidence(ae_dev1, candidate="known-good")
    dev1_uid = ae_dev1["metadata"]["uid"]
    dev1_digest = ae_dev1["status"]["evidence"]["digest"]
    _, dev1_path = export_ae("t19-dev1-evaluation", "t19-dev1-evaluation.json")
    expect_gate_allow(dev1_path)

    # Controlled defective revision: controller replicas are zero, so new
    # evaluations remain Pending while retained CRD records stay intact.
    uninstall_and_verify_cleanup()
    retained_offline = kjson(["get", "agentevaluation", "t19-dev1-evaluation"])
    assert retained_offline["metadata"]["uid"] == dev1_uid
    assert retained_offline["status"]["evidence"]["digest"] == dev1_digest
    dev2 = package_development_chart(
        f"{EXPECTED_CONTROLLER_VERSION}-dev.2",
        replicas=0, dev_revision="dev.2-defective",
    )
    helm_install(dev2)
    assert len(controller_pods()) == 0, "defective development revision unexpectedly ran a controller"
    create_ae("t19-recovered-after-restoration", candidate="known-good")
    time.sleep(3)
    pending = kjson(["get", "agentevaluation", "t19-recovered-after-restoration"])
    pending_phase = pending.get("status", {}).get("phase")
    assert pending_phase in (None, "Pending", "Queued"), f"defective controller unexpectedly advanced request: {pending_phase}"
    assert jobs_for_uid(pending["metadata"]["uid"]) == []

    # Restore to a materially restored known-good development revision. The
    # pending evaluation recovers and retained accepted records are freshly
    # re-exported from the API before gate verification.
    uninstall_and_verify_cleanup()
    dev3 = package_development_chart(
        f"{EXPECTED_CONTROLLER_VERSION}-dev.3",
        replicas=1, retention=23, dev_revision="dev.3-restored",
    )
    helm_install(dev3, ["--set", "manager.jobRetentionSeconds=23"])
    dev3_args = kjson(["get", "deployment", "evalgate-controller"])["spec"]["template"]["spec"]["containers"][0]["args"]
    assert "--job-retention-seconds=23" in dev3_args
    check_manager_workload_chart_only = kjson(["get", "deployment", "evalgate-controller"])["spec"]["template"]["metadata"].get("annotations", {})
    assert check_manager_workload_chart_only.get("evalgate.northlift.dev/dev-revision") == "dev.3-restored"
    ae = wait_ae("t19-recovered-after-restoration", timeout=90)
    assert (ae["status"]["phase"], ae["status"]["reasonCode"], ae["status"]["attempt"]) == ("Accepted", "Approved", 1)
    assert_evidence(ae, candidate="known-good")
    _, path = export_ae("t19-recovered-after-restoration", "t19-recovered-after-restoration.json")
    expect_gate_allow(path)
    fresh_retained, fresh_retained_path = export_ae("t19-retained-before-revision", "t19-retained-reexport.json")
    fresh_dev1, fresh_dev1_path = export_ae("t19-dev1-evaluation", "t19-dev1-reexport.json")
    assert fresh_retained["status"]["phase"] == "Accepted"
    assert fresh_dev1["metadata"]["uid"] == dev1_uid and fresh_dev1["status"]["evidence"]["digest"] == dev1_digest
    expect_gate_allow(fresh_retained_path)
    expect_gate_allow(fresh_dev1_path, candidate="known-good")
    record("T19", True, "uninstall retained CRD/evaluations; materially changed dev.1->dev.2-defective->dev.3-restored revisions blocked and recovered an evaluation; fresh post-restoration exports of retained evidence passed the gate")
    kubectl(["delete", "agentevaluations", "--all", "--wait=true", "--timeout=60s"])


def initialize_environment() -> None:
    global LOCAL_MANIFEST, SUITE_DIGEST
    ARTIFACTS.mkdir(parents=True, exist_ok=True)
    context = run(["kubectl", "config", "current-context"]).stdout.strip()
    assert context == f"kind-{CLUSTER_NAME}", f"unexpected selected context {context!r}"
    cluster_uid = run(["kubectl", "get", "namespace", "kube-system", "-o", "jsonpath={.metadata.uid}"]).stdout.strip()
    assert cluster_uid, "disposable cluster identity is empty"
    owner_file = Path(os.environ.get("OWNERSHIP_FILE", str(ROOT / ".local" / "kind-ownership" / CLUSTER_NAME)))
    assert owner_file.is_file(), f"missing ownership marker {owner_file}"
    marker_lines = [line.strip() for line in owner_file.read_text(encoding="utf-8").splitlines() if line.strip()]
    assert marker_lines == [context, cluster_uid], "cluster identity does not match ownership marker"
    nodes = run(["kubectl", "get", "nodes", "-o", "name"]).stdout.splitlines()
    assert f"node/{CLUSTER_NAME}-control-plane" in [n.strip() for n in nodes], "expected disposable Kind node is absent"

    SUITE_DIGEST = run([str(GATE_BIN), "suite-digest"]).stdout.strip()
    assert re.fullmatch(r"sha256:[0-9a-f]{64}", SUITE_DIGEST)
    log(f"cluster={CLUSTER_NAME} namespace={NS} manager={MANAGER_IMAGE} worker={WORKER_IMAGE} suite={SUITE_DIGEST}")
    kubectl(["version", "-o", "json"], namespaced=False)
    server = json.loads(kubectl(["version", "-o", "json"], namespaced=False).stdout)["serverVersion"]["gitVersion"]
    assert server == EXPECTED_K8S, f"expected kind Kubernetes {EXPECTED_K8S}, got {server}"

    def image_ids(reference: str) -> dict[str, Any]:
        sys.path.insert(0, str(ROOT / "scripts"))
        from image_archive import inspect_saved_image

        image_id = run(["docker", "image", "inspect", "--format", "{{.Id}}", reference]).stdout.strip()
        assert image_id.startswith("sha256:")
        imported = os.environ.get("MANAGER_ARCHIVE") if reference == MANAGER_IMAGE else os.environ.get("WORKER_ARCHIVE")
        if imported and Path(imported).is_file():
            archive = Path(imported)
        else:
            archive = ARTIFACTS / (reference.replace(":", "-").replace("/", "-") + ".tar")
            run(["docker", "image", "save", reference, "-o", str(archive)])
        info = inspect_saved_image(archive, image_id)
        if not imported:
            archive.unlink()
        return {"reference": reference, **info}

    LOCAL_MANIFEST = ARTIFACTS / "local-release-manifest.json"
    revision = run(["git", "-C", str(ROOT), "rev-parse", "HEAD"]).stdout.strip()
    assert re.fullmatch(r"[0-9a-f]{40}", revision)
    LOCAL_MANIFEST.write_text(json.dumps({
        "schema": "evalgate.release-manifest/v1",
        "product": "EvalGate",
        "version": EXPECTED_CONTROLLER_VERSION,
        "tag": f"v{EXPECTED_CONTROLLER_VERSION}",
        "sourceRevision": revision,
        "chart": {
            "name": "evalgate", "version": EXPECTED_CONTROLLER_VERSION,
            "file": f"evalgate-{EXPECTED_CONTROLLER_VERSION}.tgz",
            "sha256": "sha256:" + "0" * 64,
        },
        "images": [image_ids(MANAGER_IMAGE), image_ids(WORKER_IMAGE)],
    }, indent=2) + "\n", encoding="utf-8")

    mem_kib = 0
    try:
        for line in Path("/proc/meminfo").read_text(encoding="utf-8").splitlines():
            if line.startswith("MemTotal:"):
                mem_kib = int(line.split()[1])
                break
    except OSError:
        pass
    cpu_model = ""
    try:
        for line in Path("/proc/cpuinfo").read_text(encoding="utf-8").splitlines():
            if line.lower().startswith("model name"):
                cpu_model = line.split(":", 1)[1].strip()
                break
    except OSError:
        pass
    os_info = {
        "system": os.uname().sysname,
        "release": os.uname().release,
        "machine": os.uname().machine,
        "cpuModel": cpu_model,
        "cpuCount": os.cpu_count(),
        "memoryGiB": round(mem_kib / 1024 / 1024, 2) if mem_kib else None,
        "python": sys.version.split()[0],
    }
    def tool_version(cmd: list[str]) -> str:
        proc = run(cmd, check=False, timeout=20)
        return proc.stdout.strip() or proc.stderr.strip()
    tools = {
        "kind": tool_version(["kind", "version"]),
        "helm": tool_version(["helm", "version", "--short"]),
        "docker": tool_version(["docker", "version", "--format", "{{.Server.Version}}"]),
    }
    NOTES["kubernetesVersion"] = server
    NOTES["suiteDigest"] = SUITE_DIGEST
    NOTES["managerImage"] = MANAGER_IMAGE
    NOTES["workerImage"] = WORKER_IMAGE
    NOTES["hardware"] = {**os_info, "tools": tools}
    NOTES["startedAt"] = datetime.now(timezone.utc).isoformat()


def main() -> int:
    initialize_environment()

    failure: Exception | None = None
    try:
        test_initial_install_and_known_good()
        test_rejections_and_evidence_failures()
        test_digest_policy_suite_binding()
        test_controller_recovery()
        test_timeout_retries_cancel_duplicate_capacity()
        test_recreate_and_unsupported()
        test_repeated_measurements()
        test_metrics_and_cleanup()
        test_uninstall_reinstall()
    except Exception as exc:  # noqa: BLE001
        failure = exc
        log(f"FAILURE: {exc!r}\n{traceback.format_exc()}")
        log("Controller logs (tail):")
        try:
            print(kubectl(["logs", "deployment/evalgate-controller", "--tail=80"]).stdout)
        except Exception:  # noqa: BLE001
            pass
        try:
            print("AgentEvaluations:")
            print(kubectl(["get", "agentevaluations", "-o", "wide"]).stdout)
            print("Jobs:")
            print(kubectl(["get", "jobs", "-o", "wide"]).stdout)
        except Exception:  # noqa: BLE001
            pass
    finally:
        required = {f"T{i:02d}" for i in range(1, 21)}
        for test_id in sorted(required):
            if test_id not in RESULTS:
                RESULTS[test_id] = {"status": "FAIL", "details": "not reached"}
        summary = {
            "results": RESULTS,
            "notes": NOTES,
            "finishedAt": datetime.now(timezone.utc).isoformat(),
            "error": str(failure) if failure else None,
        }
        (ARTIFACTS / "e2e-summary.json").write_text(json.dumps(summary, indent=2) + "\n", encoding="utf-8")
        log(f"summary written to {ARTIFACTS / 'e2e-summary.json'}")
        log(json.dumps(RESULTS, indent=2))
    if failure:
        return 1
    # T01-metrics and G07 are supplemental checks; T01..T20 must all pass.
    for i in range(1, 21):
        tid = f"T{i:02d}"
        if RESULTS[tid]["status"] != "PASS":
            return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
