#!/usr/bin/env bash
set -euo pipefail

prefix=$1
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
arch=$(uname -m)
case "$arch" in
  arm64) zig_arch=aarch64; zig_hash=75f1bc7a1e9852f17ec9a0c1895f767c4ec56d46bc8a834920eece1d0359dd8d ;;
  x86_64) zig_arch=x86_64; zig_hash=9af07b20319fbd0c92ee46ad23e81d6a782b1aaea2cfb8dcbff35f1d2c7ddbb7 ;;
  *) echo "Unsupported macOS architecture: $arch" >&2; exit 1 ;;
esac
mkdir -p "$stage/zig" "$stage/ghostty"
curl -fsSL --retry 3 "https://ziglang.org/download/0.17.1/zig-$zig_arch-macos-0.17.1.tar.xz" -o "$stage/zig.tar.xz"
printf '%s  %s\n' "$zig_hash" "$stage/zig.tar.xz" | shasum -a 256 -c
tar -xf "$stage/zig.tar.xz" --strip-components=1 -C "$stage/zig"
curl -fsSL --retry 3 https://codeload.github.com/ghostty-org/ghostty/tar.gz/c50ec0bb5549bcca37d8ea6f078676fa99734ea8 -o "$stage/ghostty.tar.gz"
printf '%s  %s\n' b916bf27fc4fb3a7f35af78ff48388cb340607e5e572addb86cb0b9d8ae73031 "$stage/ghostty.tar.gz" |
  shasum -a 256 -c
tar -xf "$stage/ghostty.tar.gz" --strip-components=1 -C "$stage/ghostty"
cd "$stage/ghostty"
"$stage/zig/zig" build -Demit-lib-vt -Demit-xcframework=false -Doptimize=ReleaseFast --prefix "$prefix"
