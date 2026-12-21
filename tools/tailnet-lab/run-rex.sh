#!/usr/bin/env bash
set -euo pipefail
# shellcheck source=common.sh
source "$(dirname -- "$0")/common.sh"
export SSL_CERT_FILE="$LAB_DIR/trust.pem"
umask 077
mkdir -p -- "$LAB_DIR/rex"
exec "${REX:-rex}" server run --listen "unix://$LAB_DIR/rex/node.sock" --state-dir "$LAB_DIR/rex" \
  --tailscale --tailscale-hostname rex-lab --tailscale-control-url "$control_url" --tailscale-auth-key-file "$LAB_DIR/rex.auth" "$@"
