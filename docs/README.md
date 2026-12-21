# Server and CLI

From `server/`: `go test ./...` or `go build ./cmd/spot`. On Linux, run `make` from the repository root to build `bin/spot` with terminal snapshots (requires cgo and compatible libghostty-vt).
The [parity harnesses](../tools/parity/) use [vendored input data](../tools/parity/vendor/) and private sockets.

Build with `make GOFLAGS=-buildvcs=false` for wire replay, then run the
vendored Linux suites with Python 3.12. Set `STABLE` and `PREVIEW` to copies
of the corresponding Rex executables under `$HOME/rex-trace`.

```sh
python3.12 -B tools/parity/run-clean-shell-queue.py bin/spot "$STABLE" "$PREVIEW" "$TRACE/shell.tsv"
for channel in Stable Preview; do
  python3.12 -B tools/parity/run-clean-wire-interop.py bin/spot "$STABLE" "$TRACE/shell.tsv" \
    "$TRACE/$channel-wire.tsv" "$TRACE/$channel-wire.json" --preview "$PREVIEW" --channel "$channel"
done
```

Check the printed counters; the replay scripts can exit successfully even when
a comparison fails. See [Building and installing releases](releases.md) for distribution and SSH installation.

## Linux verification

On Linux with a running systemd user manager, `spot server install` enables
`spot.socket` and attempts to enable lingering. Use `--user` to skip enabling
lingering. The socket starts the persistent server on demand. Uninstall stops
both units, removes the generated unit files, and leaves lingering alone.

Linux audio uses `pactl` and a running PulseAudio server or PipeWire with
`pipewire-pulse` and a session manager. The sound server must support loading
`module-pipe-sink` and `module-pipe-source`. Use `spot speaker record recording.wav`
to record from the 48 kHz stereo Spot Speaker, or `spot microphone send --wait input.wav`
to send signed 16-bit, 16 kHz mono audio into Spot Microphone. Use `-` instead of
a WAV path to send raw microphone PCM from stdin.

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
