#!/usr/bin/env bash
set -euo pipefail
# shellcheck source=common.sh
source "$(dirname -- "$0")/common.sh"
export SSL_CERT_FILE="$LAB_DIR/trust.pem"
umask 077
mkdir -p -- "$LAB_DIR/rex" "$LAB_DIR/rex-home"
exec env HOME="$LAB_DIR/rex-home" XDG_STATE_HOME="$LAB_DIR/rex-home" REX_AUTOSTART=false \
  "${REX:-rex}" server run --listen "unix://$LAB_DIR/rex/node.sock" --state-dir "$LAB_DIR/rex" \
  --tailscale --tailscale-hostname rex-lab --tailscale-control-url "$control_url" --tailscale-auth-key-file "$LAB_DIR/rex.auth" "$@"
