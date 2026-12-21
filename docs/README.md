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
| Linux personal server socket | `$XDG_RUNTIME_DIR/spot/server.sock` | `SPOT_RUNTIME_DIR` overrides the directory; without either, the socket is below the Spot state directory. |
| Linux machine service sockets | `/run/spot/server.sock`, `/run/spot/login-server.sock` | Reserved for machine-wide services. The replays pass private Unix endpoints explicitly. |
| Wire protocol | Existing method names, field names (including `rex_version`), and `rex.*.v1` subprotocols | These are protocol identifiers, not branding. |
| Terminal capabilities | Existing `xterm-rex` terminfo entry | Kept so Rex clients and installed terminfo entries agree on terminal capabilities. |

## Build and replay

From the repo root, run `make` to build `bin/spot`. The Linux build requires
cgo and the compatible `libghostty-vt` visible to `pkg-config` and the dynamic
loader. It includes terminal screen snapshots, so a client attaching to an
existing pane receives the saved screen before live output. For a replay build,
run `make GOFLAGS=-buildvcs=false`: the Wire version check compares the reported
dirty bit against a release build. From `server/`, `go test ./...` tests the
dependency-free variant; add `-tags ghostty` to test the Ghostty variant.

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

## Linux verification

On Linux with a running systemd user manager, `spot server install` enables
`spot.socket` and attempts to enable lingering. Use `--user` to skip enabling
lingering. The socket starts the persistent server on demand. Uninstall stops
both units, removes the generated unit files, and leaves lingering alone.

The standalone Linux smoke checks use the real Rex CLI and a raw control peer
against private real Rex and Spot servers. They do not require the sibling
`rex-map` checkout and do not replace the full shell and wire replays.

```sh
python3.12 -B tools/parity/run-linux-smoke.py bin/spot "$STABLE" "$PREVIEW" --trace-dir "$TRACE"
python3.12 -B tools/parity/run-linux-cli.py bin/spot "$STABLE" "$PREVIEW" --trace-dir "$TRACE"
python3.12 -B tools/parity/bench-linux.py "$STABLE" "$STABLE" "$PREVIEW" bin/spot --trace-dir "$TRACE"
```

Spot defaults to control API revision 57 and negotiates older revisions with
clients that request them. The smoke checks exercise this default for Preview
and pass `--api-revision=31` for the Stable comparison. The CLI run inventories the commands, aliases and
flag spellings advertised by each Rex help tree, then compares workflow outcomes
with both Rex and Spot as the client. A present help entry is not evidence that
the underlying behavior is implemented.

The benchmark uses the same Stable Rex CLI for every backend. It records setup
time for 51 real panes, server-only PSS delta per idle pane, CLI-to-terminal
input acknowledgement latency, and the rate at which a terminal child can write
a 32 MiB text file to its PTY. These are headless measurements: no renderer,
GUI, or streaming client is part of the test.
