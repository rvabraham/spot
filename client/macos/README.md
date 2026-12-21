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

### Rex Preview 2429 renderer

Rex 2429 ships a **Swift GhosttyRender Metal renderer**, not the stock Zig
`ghostty_surface_*` renderer from the pinned Ghostty app. This is a static
bundle finding, not a claim of pixel equivalence:

- `strings` on `Contents/MacOS/Rex` identifies `GhosttyRender.Renderer`,
  `MetalBackend`, `SharedTerminal`, `FrameInstanceBuilder`, `TextureAtlas`,
  `TextShaper`, and `DrawablePresentationLayer`, as well as the matching
  `swift-ghostty_GhosttyRender.bundle` resource name. The executable contains
  Metal pipeline, instanced drawing, texture upload, and drawable presentation
  selectors. `nm -m` did not expose `ghostty_surface_*`; the stripped symbol
  table alone cannot rule out statically linked code.
- Loading the resource libraries with Metal's `makeLibrary(URL:)` headlessly
  returned `text_vertex`, `text_fragment`, `cell_bg_fragment`,
  `image_vertex`, `image_fragment`, `row_strip_vertex`,
  `row_strip_fragment`, and `resize_transition_fragment` (among others) from
  `Contents/Resources/swift-ghostty_GhosttyRender.bundle/Contents/Resources/default.metallib`.
  The separate RexMacOS library contains only `tabCloseSpotlight` and
  `themeChromaPlane`. The upstream shaders in
  `src/renderer/shaders/shaders.metal` at `c50ec0bb` instead expose
  `cell_text_vertex` and `cell_text_fragment` and do not have the row-strip
  or resize-transition stages.
- `otool -L` records AppKit, CoreText, Metal, and QuartzCore. Imports include
  `CTFontDrawGlyphs`, `CTLineDraw`, and `CGBitmapContextCreate`; those are
  consistent with shaping and rasterizing glyphs for the texture atlas, not
  evidence of a CPU-drawn terminal frame. Exact per-call attribution was not
  tested by launching Rex.

Spot currently uses pinned libghostty-vt for decoded snapshots, VT state and
cell data, but AppKit still draws terminal pixels. Reconstruct the observed
Swift renderer on that stream-fed state rather than replacing the stream
with the upstream Ghostty surface's local PTY.

Preview 2429 is the visual reference when available. The action, shortcut and
Swift type maps available in the reconstruction spec are older evidence; see
`rex-map/spec/client/README.md` and `rex-map/spec/source/ghostty-boundary.md`
for the limits of those maps.
