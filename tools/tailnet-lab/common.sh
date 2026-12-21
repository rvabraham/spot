#!/usr/bin/env bash

tool_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
LAB_DIR=${LAB_DIR:-"$tool_dir/.lab"}
DNS_PORT=${DNS_PORT:-15353}
ACME_PORT=${ACME_PORT:-14000}
ACME_MGMT_PORT=${ACME_MGMT_PORT:-15000}
CONTROL_PORT=${CONTROL_PORT:-18650}
HEADSCALE=${HEADSCALE:-headscale}
PEBBLE=${PEBBLE:-pebble}
BIND_NAMED=${BIND_NAMED:-named}
control_url=http://127.0.0.1:$CONTROL_PORT
export TS_DEBUG_ACME_DIRECTORY_URL=https://127.0.0.1:$ACME_PORT/dir
if [[ $(uname -s) == Darwin ]]; then
  if ! command -v "$BIND_NAMED" >/dev/null && command -v brew >/dev/null; then
    export PATH="$(brew --prefix bind)/sbin:$PATH"
  fi
  export GODEBUG="${GODEBUG:+$GODEBUG,}x509sslcertoverrideplatform=1"
fi
