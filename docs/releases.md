# Spot releases

Download the installer from [GitHub Pages](https://rvabraham.github.io/spot/install.sh).
Run `sh install.sh --user` or add `--channel preview`, `--channel snapshot`, or
`--version VERSION`. The SSH installer uses the same script and enables the
personal systemd socket with lingering.
On Linux, local `spot server install --user` skips enabling lingering.
Both install and uninstall reject `--user` with an SSH endpoint.

1. Dispatch **Release artifacts** for `X.Y.Z`, `X.Y.Z-preview.N` or
   `X.Y.Z-snapshot.N`.
2. After approval, publish the versioned assets (including `release.json`
   and `checksums.txt`) to GitHub Releases under the matching `vVERSION` tag.
3. Configure Pages to use GitHub Actions and manually dispatch **Release Pages**.
   It uses the highest published version of each channel and does not create tags
   or releases.

Under `https://rvabraham.github.io/spot/`:

| Path | Use |
| --- | --- |
| `apt/` | APT suite `stable`, `preview` or `snapshot`, component `main` |
| `rpm/CHANNEL/ARCH/`, `arch/CHANNEL/ARCH/` | DNF/Zypper and pacman (database `spot`); use `x86_64` or `aarch64` |
| `Casks/` | Homebrew casks for Stable and Snapshot when the corresponding release contains a signed app DMG |
| `manifests/CHANNEL/` | Pinned Nix flake, AUR recipe, Scoop bucket files and WinGet submission manifests; these refer to Release assets |
| `appcast.xml` | Sparkle feed for all channels; item enclosures point to Releases |

Set `SPOT_REPO_SIGNING_KEY` to an armored signing key usable noninteractively
to sign native indexes (and Arch packages); sign RPM assets before publishing
if clients enforce package signatures. Without the secret, indexes are unsigned.
The installer verifies SHA-256; set `SPOT_RELEASE_KEYRING` to require a
detached signature for the release checksums.

To add a Sparkle feed item, upload a signed app archive and `sparkle.json`
with `filename`, numeric `build`, base64 `signature` from `sign_update -p`,
and optional `minimumSystemVersion`. Set the Pages workflow variable
`SPARKLE_PUBLIC_KEY` to the app's public key and secret
`SPARKLE_FEED_SIGNING_KEY` to its Ed25519 private key in PEM format.
The generator verifies enclosures and signs the combined and per-channel feeds.

Release artifacts builds ad-hoc-signed arm64, x86_64 and universal helper ZIPs
and `server-helper-release.json`. The default dry run uploads workflow artifacts
only; an explicit non-dry run attaches assets to an existing draft release.
On publication, Pages verifies the universal ZIP hash and signs
`channel-CHANNEL/server-helper.json`.
Give the macOS client the base64-encoded raw 32-byte Ed25519 public key for the PEM Actions secret `SPOT_SERVER_HELPER_SIGNING_KEY` as its `server-helper-public-key` bundle resource.

For a mirror, use `packaging/pages.py --release-base URL --tag vVERSION OUTPUT`
and set `SPOT_RELEASE_BASE_URL` and `SPOT_PAGES_BASE_URL` to the two mirror roots.

Linux packages leave units disabled on first install. For multi-account login,
edit `/etc/spot/accounts.jsonc` and enable `spot-login-server.socket` (on demand)
or `spot-login-server.service`; run `systemctl reload spot-login-server` after
policy edits.

The login broker supports additional Unix sockets and plain HTTP listeners
with explicit `--allow-anonymous` and account-policy grants. Plain HTTP
grants unauthenticated access to the selected account; use a trusted network.
`--pam=false` uses shadow account checks instead of opening a PAM session.
Use `--extra-listen tailnet://:PORT` for direct connections on the local
Tailscale interface, or `--extra-listen tailnet-serve:///absolute/socket` as
the Unix backend for Tailscale Serve. Use `--tailscaled-socket` to override
the Linux LocalAPI path. Account policy grants and defaults can use
`tailscale:LOGIN`, `tailscale:tag:NAME` (direct listeners), or `identified`.
The Serve socket checks its Unix peer and confirms the forwarded user with
LocalAPI; it is not a Funnel backend. Direct binding requires a kernel
interface on this build.

For an HTTP Serve listener inside the tailnet, run
`tailscale serve --bg --http=8995 unix:/absolute/socket`. Serve forwards
user identity for user-owned nodes, not tagged nodes. For tagged clients,
use the direct listener with a tag grant; neither the former owner's login
nor Headscale's synthetic `tagged-devices` login matches a tagged client.

Lab check: with tailscaled 1.106.6 and Headscale, a Serve 404 was a host
lookup mismatch, not a backend or certificate failure. The profile's
MagicDNS name was `alder`, while the generated Serve config used
`alder.tail.lab.test:8995`. Serve normalized `Host: alder` to
`alder.alder`; adding `alder.alder:8995` to the local Serve config's
`Web` map with the same handler reached the backend. Headscale 0.29.8
also made tagged peers resolvable through LocalAPI `whois` in this lab;
confirm that lookup before debugging direct tag grants.

## macOS verification

Compared on Apple silicon (macOS 26.6.2). The official Stable and Preview
app feeds both served app build 2429 (Rex 1.0.1) at their head. The app's
independent **Server Channel → Preview** offered Rex Server 1.1.0-preview.1;
that helper, not the Stable helper bundled in build 2429, is the reference
for the Preview server lifecycle.

- Preview `server start` bootstraps and explicitly starts a LaunchAgent in
  `gui/$UID`, with label `com.superlogical.rex.server.<hash>`, where
  `<hash>` is the full SHA-256 hex of the escaped Unix URL. The job's plist
  path is in the endpoint's state directory (not `~/Library/LaunchAgents`);
  the staged plist is gone after startup. There is no launchd socket
  activation, `RunAtLoad`, or `KeepAlive`. The interactive job relinquishes
  the process group and redirects both output streams to `servers/<hash>.log`
  under the application-support root. The server binds a mode-0600 socket.
  Stop removes the socket and unloads the job. SIGKILL leaves a stale socket
  and a stopped job; another explicit start recovers. Spot matches this
  lifecycle under its own namespace and data root, `~/Library/Application
  Support/spot`. The Stable helper started a detached process without that
  job when invoked directly from the terminal; the Stable app did use launchd.
  Spot defaults to API revision 57. Neither macOS CLI reports a snapshot
  field in `server status --json`. The unmanaged device-policy report
  matches Rex; Spot reads its system policy
  file at `/Library/Application Support/spot/device-policy.jsonc` and a
  forced configuration-profile value, `SpotDevicePolicy` in
  `com.rvabraham.spot`. Set it to one string containing the entire JSONC
  policy, preferably using a profile scoped to the whole Mac. Either
  store can deny a feature; neither can override a denial by allowing it.
- On both Rex helpers, local `server install --user --json` and
  `server uninstall --json` exit 1 without JSON or changes, and direct
  users to `server start`. Spot does the same. It does not install a job
  that loads on login or boot. A real logout removed both temporary jobs,
  both processes and both sockets. After reboot and automatic login on the
  test host, the Rex app was already open and had started a new Preview
  server; Spot remained stopped until an explicit CLI start. No separate
  login between logout and reboot was observed.
- Like Rex's cask, `spot-app` links the bundled CLI, generates completions
  and does not install a server service. It replaces the old Spot formula;
  the Homebrew formula named `rex` is a different project. A local,
  ad-hoc-signed DMG with the expected nested Spot helper verified the app
  placement and CLI link. Gatekeeper rejected the fixture and Homebrew's
  completion subprocesses were terminated. Rex's notarized cask installed
  and generated Bash, Fish and Zsh completions. Regular uninstall unloaded
  both jobs and removed their apps and CLI links. Zap was only dry-run to
  preserve application state. Test Spot end to end with a Developer ID-signed and
  notarized app DMG; the local DMG was a packaging fixture, not the GUI
  client.
- The Rex app requires a signed Sparkle feed and verifies archives before
  extraction. Both official feed signatures and their latest downloaded
  DMG enclosures verified with the app's public key. No Spot app archive
  or production feed was published or tested here.
  Sparkle upgraded the previous Preview app (2426) to 2429 and relaunched
  it. The app staged the 2429 bundled helper but left the existing 2426
  helper running at the same PID through `Current`. The full 2426 Preview
  DMG also verified against its own appcast enclosure signature.

### Native terminal snapshots

Build libghostty-vt from Ghostty `c50ec0bb5549bcca37d8ea6f078676fa99734ea8`
using the instructions in `packaging/check-macos-ghostty.sh`. Set
`PKG_CONFIG_PATH` to the installation's `lib/pkgconfig`, make its dylib
available to the executable, and run `CGO_ENABLED=1 go -C server build
-tags ghostty ./cmd/spot`. Without both cgo and the `ghostty` tag, Spot
cannot save the native terminal screen.

On Apple silicon, a Ghostty-enabled Spot server and Rex Preview produced
byte-identical VT captures for an 80×24 terminal printing colored text,
Unicode and a final marker before exit. This verifies live terminal output,
not the format of saved sessions.

Rex and Spot use `servers/<endpoint-hash>/snapshot/snapshot.db` below the
macOS state root. The SQLite WAL store has separate metadata, session and
block tables. The options BLOB contains JSON block options, not screen data.
In the tested Rex sessions, including one with 3,000 lines of output and
one still running at SIGKILL, the only per-block file was
`blocks/<block-id>/<generation>/state.json` relative to the snapshot
directory, with process working directory, terminal size and theme.
Generation 1 was present within a second of creating the blocks; subsequent
terminal output alone did not save another generation. A clean stop saved a
new generation. After SIGKILL, both products reopened the saved sessions
with fresh shells, without restoring their prior output or rerunning their
original commands.

Spot checks for changed sessions every 250 ms; this approximates the
observed Rex checkpoint timing. The SQLite session revision still reflects
Spot's own session revision model. Non-macOS Spot builds keep their existing
fixture store; the native Ghostty disk-write test exercises emulator
suspension separately from macOS server session persistence.

### Bundled helper handoff for the macOS client

Rex ships its signed helper (`com.superlogical.rex.server`) at
`Contents/Helpers/Rex Server.rex`, with `Contents/MacOS/rex` inside it.
The build 2429 app and its bundled helper both advertise build 2429.
The app copies a whole helper bundle to
`~/Library/Application Support/com.superlogical.rex/RexServer/Versions/2429/Rex Server.app`
and launches through `Versions/Current/Rex Server.app/Contents/MacOS/rex`.
`Current` was a directory, not a symlink. The separate server update
staged a signed `download-1.1.0-preview.1/Rex Server.app`, replaced
`Current` and restarted the same endpoint with a new PID.
**Use Bundled Server** warned that running processes would stop, then
restored the bundled 1.0.1 helper and restarted with another new PID.

The Spot macOS client should ship a signed nested helper with separate
app build and helper version/API metadata. Install a versioned copy
outside the outer app, then start from a stable `Current` path so the
launchd job does not depend on the app's installation path. Keep the
bundled copy available even when selecting a separate server channel.
For a channel update, verify the downloaded helper and check API
compatibility before replacing anything. The Rex binary references a
separate `public/rex-server/` release path, signed release records and
Developer ID checks; the exact catalog request was not verified.
Warn that restarting ends
running processes; after confirmation, stage the complete bundle, stop
and unload the old job, atomically replace `Current`, restart the same
endpoint and confirm the selected version/PID. Spot exposes
`version --json`, `server status --json` (including instance ID),
`server start --json` (including `started`), and `server stop --if-idle`.
Use an explicit Unix socket and private state directory. Do not discard persisted
sessions. Offer **Use Bundled Server** as an explicit restart back to
the shipped version. For outer app updates keep Sparkle verification
enabled and stage the new app's bundled helper on relaunch without
restarting a compatible running server. When the bundled channel is
selected, activate the staged helper on the next server restart, not
merely because the app was replaced. Retain the
previous known-good helper until the replacement is healthy. With the
updated `Current` helper made non-executable, Rex showed **Rex Server
Failed** and offered **Start Again** and **Open Diagnostics…**. It did not
switch to the retained helper. Restoring execute permission let **Start
Again** start the same Preview version. This was a failed start after a
completed update. The atomic replacement order and recovery from a failure
after activation remain unverified.

When Rex was killed during a download of Snapshot 1.1.0-snapshot.3557,
the running Preview 1.1.0-preview.1 PID and `Current` were unchanged.
After reopening Rex, Snapshot was still offered and the partial file
remained outside `Versions` even after a successful retry. In a second
attempt, truncating the in-progress archive produced **Could not check for a server** and **The
download doesn't match the release, so it was thrown away.** Rex removed
that transfer file, left no staged Snapshot helper, kept Preview running
and offered **Install…** again.

To match Rex, use a URLSession download task and leave its partial `$TMPDIR/CFNetworkDownload_<6 random chars>.tmp` untouched if the transfer is interrupted, including on retry.
The Spot client should keep downloads and unverified bundles out of
`Current`, leave the old server running on transfer or verification
failure, report the failure with a retry action, and remove a completed
archive rejected by verification. The separate Rex and Spot CLI installers
both removed their temporary staging directories after an interrupted
fixture transfer and again after a successful retry.
This does not exercise a Spot app-managed helper update.
