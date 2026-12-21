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
`SPARKLE_PUBLIC_KEY` to the app's public key. The generator verifies the
enclosure signature; it does not sign the feed itself.

For a mirror, use `packaging/pages.py --release-base URL --tag vVERSION OUTPUT`
and set `SPOT_RELEASE_BASE_URL` and `SPOT_PAGES_BASE_URL` to the two mirror roots.

Linux packages leave units disabled on first install. For multi-account login,
edit `/etc/spot/accounts.jsonc` and enable `spot-login-server.socket` (on demand)
or `spot-login-server.service`; run `systemctl reload spot-login-server` after
policy edits.
