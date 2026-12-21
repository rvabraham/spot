# Spot for macOS

The native client target uses SwiftUI and AppKit. Build on macOS with Xcode,
Go, and a compatible libghostty-vt installation. Use the Ghostty source revision
`c50ec0bb5549bcca37d8ea6f078676fa99734ea8`; its VT build is:

```sh
zig build -Demit-lib-vt -Doptimize=ReleaseFast --prefix "$GHOSTTY_PREFIX"
```

From this directory:

```sh
xcodebuild -project Spot.xcodeproj -target Spot -configuration Debug \
  GHOSTTY_PREFIX="$GHOSTTY_PREFIX" GO_BINARY="$(command -v go)" \
  SYMROOT="$PWD/build" build
open build/Debug/Spot.app
```

The target bundles the Ghostty library and builds the Spot server from the
sibling server module in this repository. Use the native build architecture.
The client only connects to its own bundled server on a fresh private Unix
socket, with an isolated temporary home and no restored server state.

For headless verification:

```sh
xcodebuild -project Spot.xcodeproj -scheme Spot \
  -destination 'platform=macOS,name=My Mac' -parallel-testing-enabled NO \
  GHOSTTY_PREFIX="$GHOSTTY_PREFIX" GO_BINARY="$(command -v go)" test
```

The hostless tests do not open the app and attach an offscreen terminal image
to the Xcode test result.

Export an offscreen image from the Xcode test result and compare it to the
corresponding build 2429 capture when available:

```sh
xcrun xcresulttool export attachments --path "$RESULT" --output-path "$ARTIFACTS"
swift ../../tools/parity/compare-offscreen.swift \
  "$HOME/repos/rex-map/captures/golden-2429/$GOLDEN" "$ACTUAL" "$ARTIFACTS/diff.png"
```

Use the same surface, theme, state, crop, and physical pixel dimensions for
both inputs. The tool does not crop, scale, or align; it compares decoded
sRGB pixels and marks differences in magenta. Exact equality is the default;
the optional fourth argument is the maximum number of changed pixels.

The terminal currently uses pinned libghostty-vt for snapshot decoding, VT
state, and cell data; AppKit still draws its pixels. The pinned upstream
Ghostty Metal surface API uses its own local PTY and provides no API to attach
the Spot stream or restore its Ghostty snapshot into that surface. Replacing
AppKit drawing requires a remote-stream and snapshot bridge to the native
renderer, not a switch to a different libghostty-vt function.

Preview 2429 is the visual reference when available. The action, shortcut and
Swift type maps available in the reconstruction spec are older evidence; see
`rex-map/spec/client/README.md` and `rex-map/spec/source/ghostty-boundary.md`
for the limits of those maps.
