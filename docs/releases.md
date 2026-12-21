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

The Rex 1.0.1 DMG's helper CLI documents local `server install` as
Linux/systemd and Windows only. Its detached server uses launchd; the DMG
does not ship a server LaunchAgent plist (its embedded LaunchDaemon is for
the microphone helper). Spot uses a per-socket GUI-domain job for
`server start`, not a persistent `server install` service on macOS.

Still needed on macOS: run `rex server install --user --json` and
`rex server uninstall --json` and compare Spot's rejection; start both
servers and compare `launchctl print gui/$(id -u)`, socket permissions,
logs, and stop/restart behavior. Test the Spot formula on Intel and ARM
with `brew install` and `spot version`; no upstream Rex Homebrew formula
or cask was established. In the Rex app exercise **Update Server** and
**Use Bundled Server**, checking the selected helper before and after
restart. The Rex DMG embeds `Contents/Helpers/Rex Server.rex`; downloaded
builds live under `~/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current`.
Spot's GUI source lives on a separate branch; its embedded-server update
and rollback are not implemented here.

### Bundled server handoff

The stable Rex 1.0.1 DMG app and embedded helper both advertise build 2429.
The app plist identifies the helper as `com.superlogical.rex.server`. The
app binary contains a separate `public/rex-server/` release path (not its
own Sparkle feed), signed release record checks, Developer ID static-code
checks, and messages for discarding the wrong bundle or falling back when
the downloaded helper cannot start. The precise catalog request and atomic
replacement order were not verified on macOS.

The Spot app should keep the bundled helper immutable; authenticate and
validate a downloaded helper's build and bundle before making it current,
and retain the bundle for rollback. Existing CLI contracts are
`version --json`, `server status --json` (PID, instance ID and revision),
`server start --json` (including `started`), and `server stop --if-idle`.
Use an explicit local socket and private state directory. Check the new
instance and negotiate the API range; do not start a replacement while the
previous instance is still running. The DMG strings show these distinctions,
including a refused idle stop and a failed start falling back to the bundle.
