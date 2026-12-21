#!/usr/bin/env bash
set -euo pipefail

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/zig" "$stage/ghostty"
curl -fsSL --retry 3 https://ziglang.org/download/0.17.1/zig-aarch64-macos-0.17.1.tar.xz -o "$stage/zig.tar.xz"
printf '%s  %s\n' 75f1bc7a1e9852f17ec9a0c1895f767c4ec56d46bc8a834920eece1d0359dd8d "$stage/zig.tar.xz" |
  shasum -a 256 -c
tar -xf "$stage/zig.tar.xz" --strip-components=1 -C "$stage/zig"
curl -fsSL --retry 3 https://codeload.github.com/ghostty-org/ghostty/tar.gz/c50ec0bb5549bcca37d8ea6f078676fa99734ea8 -o "$stage/ghostty.tar.gz"
printf '%s  %s\n' b916bf27fc4fb3a7f35af78ff48388cb340607e5e572addb86cb0b9d8ae73031 "$stage/ghostty.tar.gz" |
  shasum -a 256 -c
tar -xf "$stage/ghostty.tar.gz" --strip-components=1 -C "$stage/ghostty"
(
  cd "$stage/ghostty"
  "$stage/zig/zig" build -Demit-lib-vt -Demit-xcframework=false -Doptimize=ReleaseFast --prefix "$stage/vt"
)

export PKG_CONFIG_PATH="$stage/vt/lib/pkgconfig"
export DYLD_LIBRARY_PATH="$stage/vt/lib"
export CGO_ENABLED=1
cd server
go build -tags ghostty -o "$stage/spot" ./cmd/spot
"$stage/spot" version
go test -tags ghostty -v -count=1 -run '^TestGhosttySnapshotWritesToDisk$' ./blocks/terminal |
  tee "$stage/snapshot-test.log"
grep -F -- '--- PASS: TestGhosttySnapshotWritesToDisk' "$stage/snapshot-test.log"
