# Spot server import

The Go server and CLI in `server/` are derived from `rex-map/spec/source/clean/`.
Keep that tree unchanged as provenance. In the sibling `rex-map` checkout, start
with [the reconstruction spec](../../rex-map/spec/REX-RECREATION-SPEC.md),
[architecture](../../rex-map/spec/architecture.md),
[protocol](../../rex-map/spec/protocol.md), and
[the coverage ledger and known gaps](../../rex-map/spec/source/clean/PROGRESS.md).

| Surface | Spot identity | Compatibility |
| --- | --- | --- |
| CLI and module | `spot`, `github.com/rvabraham/spot/server` | Copied Rex clients can target a private Spot server. |
| Environment | `SPOT_*` (e.g. `SPOT_SERVER`, `SPOT_CONFIG`, `SPOT_RUNTIME_DIR`) | The harness also sets `REX_*` for the copied Rex clients. |
| Configuration | `~/.config/spot/init.lua` on Unix, or under `XDG_CONFIG_HOME` | `spot` is the Lua global; `rex` remains an alias. |
| Server state | `~/Library/Application Support/spot/` on macOS; `~/.local/state/spot/` on Linux | `XDG_STATE_HOME` or `--state-dir` overrides the default. |
| Linux service sockets | `/run/spot/server.sock`, `/run/spot/login-server.sock` | The replays pass private Unix endpoints explicitly. |
| Wire protocol | Existing method names, field names (including `rex_version`), and `rex.*.v1` subprotocols | These are protocol identifiers, not branding. |
| Terminal capabilities | Existing `xterm-rex` terminfo entry | Kept so Rex clients and installed terminfo entries agree on terminal capabilities. |

## Build and replay

From `server/`, run `go test ./...` or `go build -o ../bin/spot ./cmd/spot`
after creating `bin/` at the repository root. For Ghostty terminal support,
install the compatible `libghostty-vt`, make it available to `pkg-config` and the
dynamic loader, and pass `-tags ghostty`. For a replay build, add
`-buildvcs=false`: the Wire version check compares the reported dirty bit
against a release build.

From the repo root, with Python 3.12, run the replays below. The queue,
wire expectations, and helper code are in `tools/parity/vendor/`; the
replays do not need a sibling `rex-map` checkout.
`TRACE` is a persistent evidence directory, such as `$HOME/rex-trace`.
`STABLE` and `PREVIEW` must be copied Rex executables under `$HOME/rex-trace`.
`REAL_BASELINE` holds matching `Stable-real.json` and `Preview-real.json`; omit
that flag to collect a new real-client baseline.

```sh
python3.12 -B tools/parity/run-clean-shell-queue.py \
  bin/spot "$STABLE" "$PREVIEW" "$TRACE/spot-shell.tsv" \
  --real-baseline "$REAL_BASELINE" --jobs 2
python3.12 -B tools/parity/run-clean-wire-interop.py \
  bin/spot "$STABLE" "$TRACE/spot-shell.tsv" "$TRACE/spot-wire.tsv" \
  "$TRACE/spot-wire.json" --preview "$PREVIEW" --ghostty-library "$GHOSTTY_LIBRARY"
```

Check the output counters: **497/497 Stable**, **510/510 Preview**, and
**28 Wire pass, 0 fail**. The scripts may exit successfully even with comparison
failures. These gates cover private headless interoperability, not macOS GUI,
accessibility, performance, or runtime parity on Linux or Windows. The Windows
build is blocked by Unix-specific Kitty transfers and SSH tunnel helpers. No
Spot package distribution is included. Remote installation requires a
`SPOT_PACKAGE_HOST` serving `/spot/install.sh`.
