#!/usr/bin/env bash
# Execute a command only after validating the explicit project runtime endpoint.
set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"
exec "$@"
