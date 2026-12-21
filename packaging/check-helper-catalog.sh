#!/usr/bin/env bash
set -euo pipefail

version=$1
assets=$2
output=$3
revision=3e19a8c05577ae74d2e03144b6cd477599312ae9
source_url="https://raw.githubusercontent.com/rvabraham/spot/$revision/client/macos/Sources"
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
umask 077
export PATH="$(brew --prefix openssl@3)/bin:$PATH"

curl -fsSL --retry 3 "$source_url/ServerVersions.swift" -o "$stage/ServerVersions.swift"
curl -fsSL --retry 3 "$source_url/SpotConnection.swift" -o "$stage/SpotConnection.swift"
openssl genpkey -algorithm Ed25519 -out "$stage/helper.pem"
openssl pkey -in "$stage/helper.pem" -pubout -outform DER | tail -c 32 > "$stage/public-key"
python3 packaging/pages.py "$output" --tag "v$version" --helper-inputs "$assets" --helper-signing-key "$stage/helper.pem"
cp "$stage/public-key" "$output/fixture-public-key"
catalog=("$output"/channel-*/server-helper.json)
channel=${catalog[0]%/server-helper.json}
channel=${channel##*/channel-}

{
  printf '%s\n' 'import Foundation' 'import CryptoKit' 'enum SpotError: Error { case message(String) }'
  printf 'enum ControlConnection {\n'
  sed -n '/static let apiRevision = /p; /static let minimumAPIRevision = /p' "$stage/SpotConnection.swift"
  printf '}\n'
  cat <<'SWIFT'
let arguments = CommandLine.arguments
let catalog = try JSONDecoder().decode(ServerHelperCatalog.self, from: Data(contentsOf: URL(fileURLWithPath: arguments[1])))
let channel = ServerHelperCatalog.Channel(rawValue: arguments[2])!
let key = try Curve25519.Signing.PublicKey(rawRepresentation: Data(contentsOf: URL(fileURLWithPath: arguments[3])))
let url = try catalog.verify(channel: channel, key: key)
let archive = URL(fileURLWithPath: arguments[4])
let checksum = SHA256.hash(data: try Data(contentsOf: archive)).map { String(format: "%02x", $0) }.joined()
precondition(url.lastPathComponent == archive.lastPathComponent && catalog.sha256 == checksum)
let differentChannel: ServerHelperCatalog.Channel = channel == .stable ? .preview : .stable
precondition((try? catalog.verify(channel: differentChannel, key: key)) == nil)
print("Swift client accepted the helper catalog and archive SHA-256 and refused a different channel")
SWIFT
} > "$stage/main.swift"
swiftc "$stage/ServerVersions.swift" "$stage/main.swift" -o "$stage/verify"
"$stage/verify" "${catalog[0]}" "$channel" "$stage/public-key" "$assets/spot-server-macos-universal.zip"
