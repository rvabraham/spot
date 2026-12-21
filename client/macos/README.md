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

To benchmark the private bundled server and offscreen renderer, add
`-only-testing:SpotTests/PaneBenchmarkTests` to the headless command and
set `TEST_RUNNER_SPOT_PANE_BENCHMARK=1`. The suite runs one pane and then
50 simultaneous streams by default. Set `TEST_RUNNER_SPOT_BENCHMARK_PANES`
to select a smaller count. To compare with Rex Preview 2429, copy
`Contents/Helpers/Rex Server.rex` from the saved app and set
`TEST_RUNNER_SPOT_BENCHMARK_REX_COPY` to the copy's `Contents/MacOS/rex`.
Only the test harness reads this variable; both servers are launched on
fresh private sockets with isolated HOME and state. Rex accepted 51
distinct panes on one control connection, and an active duplicate for
the same client and pane returned binary `82 02`. A second client could
stream that pane concurrently.

Each sample runs the same shell output workload and an
input marker, reads the real data stream, and waits for a Metal frame. The
50-pane sample holds all streams open while rendering the workload for
each pane in sequence. The footprint metric is the hostless client-process
delta with a shared renderer, not GUI window or server memory. The shell commands and frame
geometry are in `Tests/PaneBenchmarkTests.swift` for replay.

Export an offscreen image from the Xcode test result and compare it to the
corresponding build 2429 capture when available:

```sh
xcrun xcresulttool export attachments --path "$RESULT" --output-path "$ARTIFACTS"
swift ../../tools/parity/compare-offscreen.swift \
  "$HOME/repos/rex-map/captures/golden-2429/$GOLDEN" "$ACTUAL" "$ARTIFACTS/diff.png"
```

The 2429 Settings AX captures report a 740 × 520 point window and content
split group. The 1248 × 856 Settings goldens are 1× composite captures that
include the workspace behind Settings, not the Settings content bounds.
Compare like-for-like surfaces; do not scale the Settings pane to the full
workspace capture. Use the capture directory's `manifest.json` for frame
placement and appearance mode. `settings-gaps.tsv` records the original
unresolved 2338 inventory; prefer the live 2429 bindings and observed defaults
in `rex-map/research/settings-2429-defaults.tsv` where available. An absent
persisted value in those probes is not a runtime default.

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
cell data. Reconstruct the observed Swift renderer on that stream-fed state
rather than replacing the stream with the upstream Ghostty surface's local PTY.

`xcrun metal-objdump --metallib --disassemble <terminal-metallib>` exposed
AIR disassembly and argument metadata. The text vertex instance is 40 bytes
(alignment 8): atlas origin and size, signed bearings, grid position, RGBA,
mode, and background RGBA, at offsets 0/8/16/24/28/32/36. The shared uniforms
are 176 bytes (alignment 16); their vertex transform uses
`gridOffset + grid * cellSize + (bearingX, cellHeight - bearingY) + corner * glyphSize`.
The text fragment binds monochrome and color atlases separately. Row strips
take four floats per strip and interpolate scene color over a clear color
with a per-strip shift and opacity. The resize fragment reads current and
retained scene textures, bounds-checks the previous surface after applying an
offset, and mixes the samples. `metal-source --extract=raw` yielded no files.

Preview 2429 is the visual reference when available. The action, shortcut and
Swift type maps available in the reconstruction spec are older evidence; see
`rex-map/spec/client/README.md` and `rex-map/spec/source/ghostty-boundary.md`
for the limits of those maps.
