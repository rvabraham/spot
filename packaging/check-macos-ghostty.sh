#!/usr/bin/env bash
set -euo pipefail

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
bash packaging/build-macos-ghostty.sh "$stage/vt"

export PKG_CONFIG_PATH="$stage/vt/lib/pkgconfig"
export DYLD_LIBRARY_PATH="$stage/vt/lib"
export CGO_ENABLED=1
cd server
go build -tags ghostty -o "$stage/spot" ./cmd/spot
"$stage/spot" version
go test -tags ghostty -v -count=1 -run '^TestGhosttySnapshotWritesToDisk$' ./blocks/terminal |
  tee "$stage/snapshot-test.log"
grep -F -- '--- PASS: TestGhosttySnapshotWritesToDisk' "$stage/snapshot-test.log"
