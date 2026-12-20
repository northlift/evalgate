#!/usr/bin/env bash
# Scan every tracked or untracked public project file for private
# infrastructure identifiers, credential-shaped strings and local state.
# This file is deliberately included in its own scan; no path is excepted.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  mapfile -d '' FILES < <(git ls-files -z --cached --others --exclude-standard)
else
  mapfile -d '' FILES < <(find . \
    \( -path './.git' -o -path './.local' -o -path './dist' -o -path './infra/terraform/.terraform' \) -prune -o \
    -type f -print0)
fi

# Patterns describe generic private/credential classes; they must never contain
# the actual private identifiers they are intended to detect.
PATTERNS=(
  '(^|[^0-9])(10\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}|192\.168\.[0-9]{1,3}\.[0-9]{1,3}|172\.(1[6-9]|2[0-9]|3[0-1])\.[0-9]{1,3}\.[0-9]{1,3})([^0-9]|$)'
  '-----BEGIN [A-Z ]*PRIVATE KEY-----'
  '(gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})'
  '(AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{10,}|sk-[A-Za-z0-9]{20,})'
  '(api[_-]?key|access[_-]?token|auth[_-]?token|password|passwd)[[:space:]]*[:=][[:space:]]*["'"'][^"'"']{8,}["'"']'
  '(^|[[:space:]])(current-context:)[[:space:]]*[^[:space:]]*(eks|gke|aks|prod)'
)
# Optional private denylist patterns are kept only in ignored local state, never
# in public files, and are loaded only when present for the workstation.
if [[ -f "$ROOT/.local/private-boundary-patterns.txt" ]]; then
  while IFS= read -r extra; do
    [[ -n "$extra" ]] && PATTERNS+=("$extra")
  done < "$ROOT/.local/private-boundary-patterns.txt"
fi

status=0
for pattern in "${PATTERNS[@]}"; do
  for file in "${FILES[@]}"; do
    [[ -f "$file" ]] || continue
    local_matches=""
    grep_rc=0
    local_matches="$(grep -IEin -- "$pattern" "$file" || grep_rc=$?)"
    if (( grep_rc == 2 )); then
      echo "boundary scan failed for $file: invalid pattern or read error" >&2
      exit 2
    fi
    if (( grep_rc == 0 )) && [[ -n "$local_matches" ]]; then
      echo "boundary violation in $file for pattern class: $pattern" >&2
      printf '%s\n' "$local_matches" | head -3 >&2 || true
      status=1
    fi
  done
done

for file in "${FILES[@]}"; do
  case "$file" in
    .local/*|./.local/*|dist/*|./dist/*|infra/terraform/.terraform/*|./infra/terraform/.terraform/*)
      echo "private/local build state is tracked in public file list: $file" >&2
      status=1
      ;;
  esac
done

if (( status != 0 )); then
  exit 1
fi
echo "boundary check passed (${#FILES[@]} public paths inspected)"
