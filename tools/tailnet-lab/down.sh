#!/usr/bin/env bash
set -euo pipefail
# shellcheck source=common.sh
source "$(dirname -- "$0")/common.sh"
[[ -d "$LAB_DIR" ]] || exit 0
cd -- "$LAB_DIR"
for service in headscale pebble named; do
  [[ -f "$service.pid" ]] || continue
  read -r pid < "$service.pid"
  if [[ "$pid" =~ ^[1-9][0-9]+$ ]]; then kill "$pid" 2>/dev/null || true; fi
  rm -- "$service.pid"
done
