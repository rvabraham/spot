#!/usr/bin/env bash
set -euo pipefail
# shellcheck source=common.sh
source "$(dirname -- "$0")/common.sh"
export SSL_CERT_FILE="$LAB_DIR/trust.pem"
umask 077
mkdir -p -- "$LAB_DIR/spot"
exec "${SPOT:-spot}" server run --listen "unix://$LAB_DIR/spot/node.sock" --state-dir "$LAB_DIR/spot" \
  --tailscale --tailscale-hostname spot-lab --tailscale-control-url "$control_url" --tailscale-auth-key-file "$LAB_DIR/spot.auth" "$@"
