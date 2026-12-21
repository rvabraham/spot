#!/usr/bin/env bash
set -euo pipefail

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
export HOMEBREW_NO_AUTO_UPDATE=1
export HOMEBREW_DEVELOPER=1

app="$stage/image/Spot.app"
helper="Contents/Helpers/Spot Server.app/Contents/MacOS/spot"
mkdir -p "$(dirname "$app/$helper")" "$app/Contents/MacOS" "$stage/Applications" "$stage/sparkle"
(cd server && go build -o "$app/$helper" ./cmd/spot)
printf '#!/bin/sh\nexit 0\n' > "$app/Contents/MacOS/Spot"
chmod +x "$app/Contents/MacOS/Spot"
plutil -create xml1 "$app/Contents/Info.plist"
plutil -insert CFBundleIdentifier -string com.rvabraham.spot "$app/Contents/Info.plist"
plutil -insert CFBundleExecutable -string Spot "$app/Contents/Info.plist"
plutil -insert CFBundlePackageType -string APPL "$app/Contents/Info.plist"
plutil -insert CFBundleShortVersionString -string 1.0.0 "$app/Contents/Info.plist"
plutil -insert CFBundleVersion -string 1 "$app/Contents/Info.plist"
hdiutil create -quiet -ov -format UDZO -volname Spot -srcfolder "$stage/image" "$stage/Spot.dmg"

PYTHONPATH=packaging python3 - "$stage" <<'PY'
import sys
from pathlib import Path

from build import digest
from manifests import brew_cask

stage = Path(sys.argv[1])
dmg = stage / "Spot.dmg"
brew_cask(stage, "stable", "1.0.0", 1, dmg.as_uri(), digest(dmg))
PY

cask=spot-ci/fixtures/spot-app
brew tap-new --no-git spot-ci/fixtures
tap="$(brew --repository spot-ci/fixtures)"
mkdir -p "$tap/Casks"
cp "$stage/Casks/spot-app.rb" "$tap/Casks/"
bin="$(brew --prefix)/bin/spot"
source="$stage/Applications/Spot.app/$helper"
brew install --cask --appdir="$stage/Applications" "$cask" 2>&1 | tee "$stage/brew-install.log"
grep -F "xattr -dr com.apple.quarantine \"$stage/Applications/Spot.app\"" "$stage/brew-install.log"
test -L "$bin"
test "$bin" -ef "$source"
"$bin" version
test -s "$(brew --prefix)/share/zsh/site-functions/_spot"
launchctl list > "$stage/launchctl"
if grep -F 'com.rvabraham.spot' "$stage/launchctl"; then
  echo "The cask unexpectedly loaded a Spot launchd job" >&2
  exit 1
fi
for dir in "$HOME/Library/LaunchAgents" /Library/LaunchAgents /Library/LaunchDaemons; do
  if [[ -d "$dir" && -n "$(find "$dir" -maxdepth 1 -name 'com.rvabraham.spot*' -print)" ]]; then
    echo "The cask unexpectedly installed a Spot launchd plist" >&2
    exit 1
  fi
done
zap="$HOME/.config/spot"
test ! -e "$zap"
mkdir -p "$zap"
touch "$zap/cask-test"
brew uninstall --cask --zap "$cask"
test ! -L "$bin"
test ! -e "$stage/Applications/Spot.app"
test ! -e "$zap"
brew untap spot-ci/fixtures
echo "Cask installed and linked the helper and completions without a service; uninstall and zap cleaned up"

curl --fail --silent --show-error --location --retry 3 \
  https://github.com/sparkle-project/Sparkle/releases/download/2.11.0/Sparkle-2.11.0.tar.xz \
  -o "$stage/sparkle.tar.xz"
printf '%s  %s\n' 34940e60a4f8a0b1c3bcbb8a6ecc15a0708b55d0b667e9a3bfc732df354bb89e "$stage/sparkle.tar.xz" |
  shasum -a 256 -c
tar -xf "$stage/sparkle.tar.xz" -C "$stage/sparkle"
sign_update="$stage/sparkle/bin/sign_update"
export PATH="$(brew --prefix openssl@3)/bin:$PATH"
umask 077
openssl genpkey -algorithm Ed25519 -out "$stage/fixture.pem"
openssl pkey -in "$stage/fixture.pem" -outform DER | tail -c 32 | openssl base64 -A > "$stage/sparkle.key"
public=$(openssl pkey -in "$stage/fixture.pem" -pubout -outform DER | tail -c 32 | openssl base64 -A)
signature=$("$sign_update" --ed-key-file "$stage/sparkle.key" -p "$stage/Spot.dmg")
feed="$stage/appcast.xml"
python3 packaging/appcast.py "$stage/Spot.dmg" "$feed" \
  --url https://example.test/Spot.dmg --version 1.0.0 --build 1 \
  --signature "$signature" --public-key "$public" --signing-key "$stage/fixture.pem"
"$sign_update" --ed-key-file "$stage/sparkle.key" --verify "$feed"
sed 's/Spot for Mac/Spot for Test/' "$feed" > "$stage/tampered.xml"
if "$sign_update" --ed-key-file "$stage/sparkle.key" --verify "$stage/tampered.xml"; then
  echo "Sparkle accepted a tampered appcast" >&2
  exit 1
fi
echo "Sparkle accepted the generated signed appcast and rejected a tampered copy"
