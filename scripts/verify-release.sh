#!/usr/bin/env bash
# Verify the distributed release bundle itself on a fresh disposable Kind
# cluster: checksums, released chart archive, image archives, examples archive,
# controller/worker images, failure classifications, cleanup and reinstall.
set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

: "${RELEASE_DIR:?set RELEASE_DIR to the extracted release bundle directory}"
RELEASE_DIR="$(cd "$RELEASE_DIR" && pwd)"
VERIFICATION_OUT="${VERIFICATION_OUT:-$ROOT/dist/release-verification.json}"

[[ -f "$RELEASE_DIR/release-manifest.json" ]] || { echo "missing release-manifest.json in $RELEASE_DIR" >&2; exit 2; }
[[ -f "$RELEASE_DIR/SHA256SUMS" ]] || { echo "missing SHA256SUMS in $RELEASE_DIR" >&2; exit 2; }

MANIFEST="$RELEASE_DIR/release-manifest.json"
VERSION="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1], encoding="utf-8"))["version"])' "$MANIFEST")"
REVISION="$(git -C "$ROOT" rev-parse HEAD)"
MANIFEST_REVISION="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1], encoding="utf-8"))["sourceRevision"])' "$MANIFEST")"
if [[ "$MANIFEST_REVISION" != "$REVISION" ]]; then
  echo "release manifest revision $MANIFEST_REVISION does not match checked-out revision $REVISION" >&2
  exit 2
fi
python3 - "$MANIFEST" "$RELEASE_DIR" <<'PY'
import hashlib
import json
import sys
from pathlib import Path

manifest_path = Path(sys.argv[1])
release_dir = Path(sys.argv[2])
manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
assert manifest["schema"] == "evalgate.release-manifest/v1"
assert manifest["product"] == "EvalGate"
chart = manifest["chart"]
assert chart["version"] == manifest["version"]
chart_path = release_dir / chart["file"]
assert chart_path.is_file(), chart_path
h = hashlib.sha256(chart_path.read_bytes()).hexdigest()
assert "sha256:" + h == chart["sha256"], "chart checksum mismatch in manifest"
for image in manifest["images"]:
    p = release_dir / image["archive"]
    assert p.is_file() and p.stat().st_size > 0, p
for binary in manifest["binaries"]:
    p = release_dir / binary["file"]
    assert p.is_file() and p.stat().st_size > 0, p
p = release_dir / manifest["examples"]["file"]
assert p.is_file() and p.stat().st_size > 0, p
p = release_dir / manifest["evidence"]["e2eSummary"]
assert p.is_file() and p.stat().st_size > 0, p
for export_name in manifest["evidence"].get("e2eExports", []):
    p = release_dir / export_name
    assert p.is_file() and p.stat().st_size > 0, p
PY
(
  cd "$RELEASE_DIR"
  sha256sum -c SHA256SUMS >/dev/null
)
echo "release bundle checksums and manifest verified for v$VERSION ($REVISION)"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/evalgate-release-verify.XXXXXX")"
RESULTS_TSV="$WORK/checks.tsv"
: > "$RESULTS_TSV"
cleanup() {
  local rc=$?
  set +e
  if ! "$ROOT/scripts/kind-down.sh"; then
    echo "failed to remove disposable Kind cluster during cleanup" >&2
    rc=1
  fi
  rm -rf "$WORK"
  exit "$rc"
}
trap cleanup EXIT

record_check() {
  local id="$1" detail="$2"
  printf '%s\tPASS\t%s\n' "$id" "$detail" >> "$RESULTS_TSV"
  echo "PASS $id: $detail"
}

"$ROOT/scripts/kind-down.sh"
"$ROOT/scripts/kind-up.sh"
python3 "$ROOT/scripts/scan-release-artifacts.py" "$RELEASE_DIR"

CHART_FILE="$RELEASE_DIR/evalgate-$VERSION.tgz"
MANAGER_TAR="$RELEASE_DIR/evalgate-manager-$VERSION.tar"
WORKER_TAR="$RELEASE_DIR/evalgate-worker-$VERSION.tar"
GATE="$RELEASE_DIR/evalgate-gate-linux-amd64"
chmod +x "$GATE"
tar -xzf "$RELEASE_DIR/evalgate-examples-$VERSION.tgz" -C "$WORK"
EXAMPLES="$WORK/examples"
[[ -f "$EXAMPLES/accepted/known-good.yaml" ]] || { echo "examples archive missing known-good.yaml" >&2; exit 1; }

docker load -i "$MANAGER_TAR" >/dev/null
docker load -i "$WORKER_TAR" >/dev/null
kind load docker-image "evalgate-manager:$VERSION" --name "$CLUSTER_NAME"
kind load docker-image "evalgate-worker:$VERSION" --name "$CLUSTER_NAME"

kubectl create namespace "$NAMESPACE" >/dev/null
kubectl label namespace "$NAMESPACE" \
  pod-security.kubernetes.io/enforce=restricted \
  pod-security.kubernetes.io/enforce-version=latest \
  pod-security.kubernetes.io/audit=restricted \
  pod-security.kubernetes.io/warn=restricted --overwrite >/dev/null

helm install "$HELM_RELEASE" "$CHART_FILE" --namespace "$NAMESPACE" --wait --timeout 180s >/dev/null
record_check "install-release-chart" "released chart archive installed the CRD/controller in a fresh restricted namespace"

manifest_image_ids() {
  local prefix="$1"
  python3 - "$MANIFEST" "$prefix" <<'PY'
import json
import sys
manifest = json.load(open(sys.argv[1], encoding="utf-8"))
image = next(i for i in manifest["images"] if i["reference"].startswith(sys.argv[2]))
for key in ("imageId", "configDigest", "manifestDigest", "indexDigest"):
    if image.get(key):
        print(image[key])
for digest in image.get("ociIndexDigests", []):
    print(digest)
PY
}
normalize_digest() {
  local raw="$1"
  local tail="${raw##*sha256:}"
  [[ "$tail" =~ ^[0-9a-f]{64}$ ]] && echo "sha256:$tail"
}
manager_image="$(kubectl -n "$NAMESPACE" get deploy -l app.kubernetes.io/instance="$HELM_RELEASE" -o jsonpath='{range .items[*].spec.template.spec.containers[*]}{.image}{"\n"}{end}' | head -1)"
[[ "$manager_image" == "evalgate-manager:$VERSION" ]] || { echo "unexpected manager image: $manager_image" >&2; exit 1; }
manager_image_id="$(normalize_digest "$(kubectl -n "$NAMESPACE" get pods -l app.kubernetes.io/component=controller -o jsonpath='{.items[0].status.containerStatuses[0].imageID}')")"
manager_allowed="$(manifest_image_ids evalgate-manager: | tr '\n' ' ')"
[[ -n "$manager_image_id" && " $manager_allowed " == *" $manager_image_id "* ]] || { echo "running manager image ID $manager_image_id does not match release manifest identities: $manager_allowed" >&2; exit 1; }
record_check "released-manager-image" "controller Deployment uses released image evalgate-manager:$VERSION with observed image ID matching release manifest"

wait_outcome() {
  local name="$1" want_phase="$2" want_reason="$3" timeout="${4:-120}"
  local deadline=$((SECONDS + timeout))
  local export_path="$WORK/${name}.json"
  while (( SECONDS < deadline )); do
    if kubectl -n "$NAMESPACE" get "agentevaluation/$name" -o json > "$export_path" 2>/dev/null; then
      local phase reason
      read -r phase reason < <(python3 -c 'import json,sys; s=json.load(open(sys.argv[1])).get("status",{}); print(s.get("phase",""), s.get("reasonCode",""))' "$export_path") || true
      if [[ "$phase" == "$want_phase" ]]; then
        if [[ "$reason" == "$want_reason" ]]; then
          printf '%s' "$export_path"
          return 0
        fi
        echo "AgentEvaluation $name reached phase $phase with reason $reason, expected $want_reason" >&2
        return 1
      fi
      case "$phase" in
        Accepted|Rejected|Inconclusive|Cancelled)
          echo "AgentEvaluation $name terminated unexpectedly: phase=$phase reason=$reason" >&2
          return 1
          ;;
      esac
    fi
    sleep 1
  done
  echo "timed out waiting for $name phase=$want_phase reason=$want_reason" >&2
  kubectl -n "$NAMESPACE" describe "agentevaluation/$name" >&2 || true
  return 1
}

gate_allow() {
  local evaluation="$1" candidate="$2" policy="$3" output
  if output="$("$GATE" verify --evaluation "$evaluation" --candidate "$candidate" --policy-file "$policy" --release-manifest "$MANIFEST")"; then
    [[ "$output" == PROMOTE* ]] || { echo "unexpected gate output: $output" >&2; exit 1; }
    printf '%s' "$output"
  else
    echo "gate unexpectedly denied $evaluation: $output" >&2
    exit 1
  fi
}

gate_deny() {
  local evaluation="$1" candidate="$2" policy="$3" output
  if output="$("$GATE" verify --evaluation "$evaluation" --candidate "$candidate" --policy-file "$policy" --release-manifest "$MANIFEST" 2>&1)"; then
    echo "gate unexpectedly promoted $evaluation: $output" >&2
    exit 1
  fi
  [[ "$output" == DENY:* ]] || { echo "unexpected gate denial output: $output" >&2; exit 1; }
  printf '%s' "$output"
}

assert_evidence_state() {
  local evaluation="$1" candidate="$2" present="$3"
  python3 - "$evaluation" "$candidate" "$present" <<'PY'
import json
import sys
from pathlib import Path

path, candidate, present = Path(sys.argv[1]), sys.argv[2], sys.argv[3]
obj = json.loads(path.read_text(encoding="utf-8"))
status = obj.get("status", {})
ev = status.get("evidence")
if present == "yes":
    assert isinstance(ev, dict), "expected stored evidence"
    assert ev["candidate"]["id"] == candidate, "evidence candidate mismatch"
    assert ev["evaluationUid"] == obj["metadata"]["uid"], "evidence UID mismatch"
    assert ev["digest"].startswith("sha256:"), "evidence digest missing"
elif present == "no":
    assert ev in (None, {}), "unexpected stored evidence"
    assert status.get("resultSummary") in (None, {}), "unexpected result summary"
PY
}

assert_no_owned_jobs() {
  local evaluation="$1"
  local uid
  uid="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["metadata"]["uid"])' "$evaluation")"
  local jobs
  jobs="$(kubectl -n "$NAMESPACE" get jobs -l "evalgate.northlift.dev/evaluation-uid=$uid" -o name)"
  [[ -z "$jobs" ]] || { echo "evaluation $evaluation unexpectedly created Jobs: $jobs" >&2; exit 1; }
}

kubectl -n "$NAMESPACE" apply -f "$EXAMPLES/accepted/known-good.yaml" >/dev/null
AE_GOOD="$(wait_outcome demo-known-good Accepted Approved 90)"
uid="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["metadata"]["uid"])' "$AE_GOOD")"
job_name="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["status"]["jobName"])' "$AE_GOOD")"
worker_image="$(kubectl -n "$NAMESPACE" get "job/$job_name" -o jsonpath='{.spec.template.spec.containers[0].image}')"
[[ "$worker_image" == "evalgate-worker:$VERSION" ]] || { echo "unexpected worker image: $worker_image" >&2; exit 1; }
worker_image_id="$(normalize_digest "$(kubectl -n "$NAMESPACE" get pods -l "job-name=$job_name" -o jsonpath='{.items[0].status.containerStatuses[0].imageID}')")"
worker_allowed="$(manifest_image_ids evalgate-worker: | tr '\n' ' ')"
[[ -n "$worker_image_id" && " $worker_allowed " == *" $worker_image_id "* ]] || { echo "observed worker image ID $worker_image_id does not match release manifest identities: $worker_allowed" >&2; exit 1; }
assert_evidence_state "$AE_GOOD" known-good yes
promotion="$(gate_allow "$AE_GOOD" known-good "$EXAMPLES/policies/default-policy.json")"
record_check "known-good-promotion" "released worker image $worker_image produced Accepted/Approved evidence whose observed image ID matches the release manifest; released gate returned PROMOTE"
record_check "promotion-output" "$promotion"

kubectl -n "$NAMESPACE" apply -f "$EXAMPLES/rejected/behavioral-regression.yaml" >/dev/null
AE_REG="$(wait_outcome demo-behavioral-regression Rejected BehavioralRegression 90)"
assert_evidence_state "$AE_REG" behavioral-regression yes
gate_deny "$AE_REG" behavioral-regression "$EXAMPLES/policies/default-policy.json" >/dev/null
record_check "behavioral-regression-rejection" "released bundle rejected behavioral regression with verified stored candidate-bound evidence; gate denied promotion"

kubectl -n "$NAMESPACE" apply -f "$EXAMPLES/rejected/policy-violation.yaml" >/dev/null
AE_POL="$(wait_outcome demo-policy-violation Rejected CriticalPolicyViolation 90)"
assert_evidence_state "$AE_POL" policy-violation yes
gate_deny "$AE_POL" policy-violation "$EXAMPLES/policies/default-policy.json" >/dev/null
record_check "critical-policy-violation-rejection" "released bundle rejected forbidden critical tool at full pass rate with verified stored evidence; gate denied promotion"

kubectl -n "$NAMESPACE" apply -f "$EXAMPLES/rejected/unsupported-candidate.yaml" >/dev/null
AE_INVALID="$(wait_outcome demo-invalid-candidate Rejected UnsupportedCandidate 30)"
assert_no_owned_jobs "$AE_INVALID"
assert_evidence_state "$AE_INVALID" arbitrary-untrusted-agent no
record_check "unsupported-candidate-rejection" "released controller rejected non-allowlisted candidate with no owned Job, evidence or summary"

kubectl -n "$NAMESPACE" apply -f "$EXAMPLES/rejected/wrong-suite-digest.yaml" >/dev/null
AE_WRONG_SUITE="$(wait_outcome demo-invalid-suite-digest Rejected SuiteDigestMismatch 30)"
assert_no_owned_jobs "$AE_WRONG_SUITE"
assert_evidence_state "$AE_WRONG_SUITE" known-good no
record_check "wrong-suite-digest-rejection" "released controller rejected a suite digest mismatch with no owned Job, evidence or summary"

kubectl -n "$NAMESPACE" apply -f "$EXAMPLES/inconclusive/worker-crash.yaml" >/dev/null
AE_CRASH="$(wait_outcome demo-worker-crash Inconclusive WorkerFailed 90)"
assert_evidence_state "$AE_CRASH" worker-crash no
gate_deny "$AE_CRASH" worker-crash "$EXAMPLES/policies/default-policy.json" >/dev/null
record_check "worker-crash-inconclusive" "released bundle classified a failed worker Job as Inconclusive/WorkerFailed with no evidence/summary; gate denied promotion"

kubectl -n "$NAMESPACE" apply -f "$EXAMPLES/inconclusive/missing-evidence.yaml" >/dev/null
AE_MISSING="$(wait_outcome demo-missing-evidence Inconclusive MissingEvidence 90)"
assert_evidence_state "$AE_MISSING" missing-evidence no
gate_deny "$AE_MISSING" missing-evidence "$EXAMPLES/policies/default-policy.json" >/dev/null
record_check "missing-evidence-inconclusive" "released bundle classified absent evidence as Inconclusive/MissingEvidence with no stored evidence/summary; gate denied promotion"

kubectl -n "$NAMESPACE" apply -f "$EXAMPLES/inconclusive/timeout.yaml" >/dev/null
AE_TIMEOUT="$(wait_outcome demo-timeout Inconclusive ExecutionTimeout 120)"
assert_evidence_state "$AE_TIMEOUT" timeout no
gate_deny "$AE_TIMEOUT" timeout "$EXAMPLES/policies/timeout-policy.json" >/dev/null
record_check "timeout-inconclusive" "released bundle enforced the 3s policy duration deadline and classified Inconclusive/ExecutionTimeout with no evidence/summary; gate denied promotion"

helm uninstall "$HELM_RELEASE" --namespace "$NAMESPACE" --wait >/dev/null
if [[ -n "$(kubectl -n "$NAMESPACE" get deployment -l app.kubernetes.io/instance="$HELM_RELEASE" -o name)" ]]; then
  echo "controller Deployment survived helm uninstall" >&2
  exit 1
fi
if kubectl -n "$NAMESPACE" get service -l app.kubernetes.io/instance="$HELM_RELEASE" -o name | grep -q .; then
  echo "Service survived helm uninstall" >&2
  exit 1
fi
kubectl get crd agentevaluations.evalgate.northlift.dev >/dev/null
kubectl -n "$NAMESPACE" get agentevaluation/demo-known-good >/dev/null
record_check "uninstall-cleanup-and-crd-retention" "helm uninstall removed release workloads/services while retaining the CRD and its evaluation records"

helm install "$HELM_RELEASE" "$CHART_FILE" --namespace "$NAMESPACE" --wait --timeout 180s >/dev/null
sed 's/name: demo-known-good/name: release-reinstall-known-good/' "$EXAMPLES/accepted/known-good.yaml" > "$WORK/reinstall.yaml"
kubectl -n "$NAMESPACE" apply -f "$WORK/reinstall.yaml" >/dev/null
AE_REINSTALL="$(wait_outcome release-reinstall-known-good Accepted Approved 90)"
assert_evidence_state "$AE_REINSTALL" known-good yes
gate_allow "$AE_REINSTALL" known-good "$EXAMPLES/policies/default-policy.json" >/dev/null
record_check "reinstall-evaluates-accepted" "reinstalling the released chart after uninstall evaluated a fresh known-good candidate as Accepted/Approved with verified evidence and gate promotion"

mkdir -p "$(dirname "$VERIFICATION_OUT")/exports"
cp "$WORK"/*.json "$(dirname "$VERIFICATION_OUT")/exports/"
(
  cd "$(dirname "$VERIFICATION_OUT")"
  tar --sort=name --mtime='UTC 2026-01-01' --owner=0 --group=0 --numeric-owner \
    -czf release-verification-exports.tgz exports
)
python3 - "$VERIFICATION_OUT" "$RESULTS_TSV" "$RELEASE_DIR" "$MANIFEST" "$REVISION" "$VERSION" "$uid" "$job_name" "$promotion" <<'PY'
import json
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path

out, tsv, release_dir, manifest_path, revision, version, uid, job_name, promotion = sys.argv[1:]
manifest = json.loads(Path(manifest_path).read_text(encoding="utf-8"))
checks = []
for line in Path(tsv).read_text(encoding="utf-8").splitlines():
    check_id, result, details = line.split("\t", 2)
    checks.append({"id": check_id, "result": result, "details": details})

server_version = json.loads(
    subprocess.check_output(["kubectl", "version", "-o", "json"], text=True)
).get("serverVersion", {}).get("gitVersion", "unknown")
kind_version = " ".join(subprocess.check_output(["kind", "version"], text=True).split()[:2])
helm_version = subprocess.check_output(["helm", "version", "--short"], text=True).strip()

summary = {
    "schema": "evalgate.release-verification/v1",
    "result": "PASS",
    "releaseTag": f"v{version}",
    "version": version,
    "sourceRevision": revision,
    "verifiedAt": datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z"),
    "environment": {
        "cluster": "fresh disposable Kind cluster",
        "kubernetesServer": server_version,
        "kind": kind_version,
        "helm": helm_version,
    },
    "artifactVerification": {
        "sha256sums": "all assets verified",
        "releaseManifest": "schema, revision, chart digest and asset presence verified",
        "chart": manifest["chart"],
        "images": manifest["images"],
        "examplesArchive": manifest["examples"]["file"],
        "binaries": manifest["binaries"],
    },
    "checks": checks,
    "knownGoodExecution": {"evaluationUid": uid, "jobName": job_name},
    "promotionOutput": promotion,
    "executionExportsArchive": "release-verification-exports.tgz",
}
Path(out).write_text(json.dumps(summary, indent=2) + "\n", encoding="utf-8")
print(f"release verification passed; wrote {out}")
PY
