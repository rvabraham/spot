#!/usr/bin/env bash
set -euo pipefail
# shellcheck source=common.sh
source "$(dirname -- "$0")/common.sh"
LAB_DIR=$(cd -- "$LAB_DIR" && pwd -P)
export SSL_CERT_FILE="$LAB_DIR/trust.pem"
cd -- "$tool_dir/../../server"
if (( $# == 0 )); then set -- rex-lab.certs.example.test spot-lab.certs.example.test; fi
exec go run "$tool_dir/peer.go" "$LAB_DIR" "$control_url" "$@"
