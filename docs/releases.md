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
| `manifests/CHANNEL/` | Homebrew formula, pinned Nix flake, AUR recipe, Scoop bucket files and WinGet submission manifests; these refer to Release assets |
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
  Spot still reports API revision 31 (Preview reports 57) and does not
  implement Preview's device-policy status or native snapshot format.
- On both Rex helpers, local `server install --user --json` and
  `server uninstall --json` exit 1 without JSON or changes, and direct
  users to `server start`. Spot does the same. It does not install a job
  that loads on login or boot. Logout and reboot were not tested.
- The generated Spot formula was installed, upgraded and tested from a
  local Apple silicon Homebrew tap. It installs `spot`, `spot-open` and
  Bash, Zsh and Fish completions. Intel archives were built but not
  installed or executed. The Rex cask is `brew install --cask rex-app`;
  `rex-app@snapshot` also exists. The Homebrew formula named `rex` is a
  different project. The Rex cask links the CLI out of the app's helper
  bundle and generates completions, as verified by installing the Stable
  cask; it does not install a server service.
- The Rex app requires a signed Sparkle feed and verifies archives before
  extraction. Both official feed signatures and their latest downloaded
  DMG enclosures verified with the app's public key. No Spot app archive
  or production feed was published or tested here.
  Sparkle upgraded the previous Preview app (2426) to 2429 and relaunched
  it. The app staged the 2429 bundled helper but left the existing 2426
  helper running at the same PID through `Current`. The full 2426 Preview
  DMG also verified against its own appcast enclosure signature.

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
previous known-good helper until the replacement is healthy. Rex's app
contains a fallback message for a downloaded helper that cannot start,
but the verifier did not observe automatic rollback or the atomic
replacement order. This branch does
not change the app.
