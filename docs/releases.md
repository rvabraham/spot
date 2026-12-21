# Spot releases

Spot uses GitHub Releases in `rvabraham/spot`. No release is published by the
build workflow. Installation URLs will return 404 until the first release and
its channel pointer are published. The repository is currently private;
publishing a release there does not grant anonymous download access. The
installer and generated manifests assume asset URLs are reachable without
GitHub credentials, including from a fresh SSH host. For a private rollout,
stage approved assets on an accessible mirror and use
`SPOT_RELEASE_BASE_URL` and `build.py index --base` for that mirror.

| Release asset | Where it belongs | Purpose |
| --- | --- | --- |
| `spot-OS-ARCH.*`, `checksums.txt`, `release.json`, `source-commit.txt` | `vX.Y.Z[-preview.N\|-snapshot.N]` | Versioned server and CLI artifacts; do not replace them after publishing |
| `packaging.tar.gz`, `repositories.tar.gz`, `spot-nix.tar.gz` | Same versioned release | Manifests, repository tree, and pinned flake |
| `install.sh`, `version.txt`, `release.json` | `channel-stable`, `channel-preview`, `channel-snapshot` | Mutable channel pointers; update these only after the versioned assets are available |
| `appcast.xml` | The corresponding channel release | Sparkle feed for a separately built, signed macOS GUI archive |

Use `X.Y.Z` for Stable, `X.Y.Z-preview.N` for Preview, and
`X.Y.Z-snapshot.N` for Snapshot (Bleeding Edge). MSI maps the prerelease
counter to ProductVersion's third field; keep that counter increasing
within the same major/minor and channel on Windows. It does not use the
package-manager ordering Rex reserves for snapshot builds.

## Build and promote

Dispatch **Release artifacts** at the commit to ship, with the version (no
leading `v`). The workflow tests the server, builds amd64 and arm64 for Linux,
macOS, Windows and FreeBSD, and produces `release-and-channel-inputs`. It does
not create tags, publishing credentials, or GitHub Releases. The workflow
needs to be on the default branch before GitHub exposes the manual trigger.

The equivalent Linux commands (Go, Python 3.11+, dpkg-deb, rpm, zstd, apt-utils,
createrepo_c and bsdtar) are:

```sh
version=0.1.0
for arch in amd64 arm64; do
  python3 packaging/build.py build linux "$arch" "$version" "dist/v$version"
done
python3 packaging/build.py index "$version" "dist/v$version"
python3 packaging/manifests.py "dist/v$version/release.json" dist/manifests
python3 packaging/repositories.py "dist/v$version" dist/repos stable
```

For a local mirror put the version directory and a `channel-stable` directory
containing `install.sh` and a single version line in `version.txt` under the
same HTTP root. Run the index command with `--base` set to that root to make
the generated manifests point to it.

After publishing is approved, place the versioned assets on the version tag
before updating the matching channel release. Publish or update
`version.txt` last. Keep versioned assets available for downgrades and for
manifests that point at old versions.

## Install and update

```sh
curl -fsSLO https://github.com/rvabraham/spot/releases/download/channel-stable/install.sh
sh install.sh --user
sh install.sh --user --channel preview
sh install.sh --user --version 0.1.0
spot server install --yes --channel preview ssh://USER@HOST
```

Running as an ordinary user installs into `~/.local/bin`; put that
directory on PATH. `--tarball` installs into `/usr/local/bin`. Running as
root defaults to a supported native package manager, with tarball fallback;
`--package` requires a native package manager rather than falling back.
The script downloads versioned assets rather than adding a native repository.
Like Rex, Spot's Linux packages ship system and personal units but leave them
disabled on first install. Select `sudo systemctl enable --now spot.service`
for the shared server, or `sudo systemctl enable --now spot.socket` to start
it on demand. Package upgrades and downgrades restart an already-running
shared service without changing enablement or starting a stopped service.
They don't restart personal services; use `systemctl --user restart
spot.service` when ready to switch the running personal server. The package
does not ship a multi-account login service.

Remote installation downloads the installer on the initiating machine and
runs it on the Linux host. `--package` stages the script for noninteractive
sudo; the default sends it over stdin for a per-user install. Both methods
then enable `spot.socket` in the remote user's systemd manager and verify
that the server answers on `$XDG_RUNTIME_DIR/spot/server.sock`. The socket
starts the personal server on the first connection. The installer requests
lingering so the socket is available after logout and at boot; pass `--user`
to skip that request. A working systemd user manager is required. With a
mirror, set `SPOT_RELEASE_BASE_URL` to its root on the initiating machine;
both machines must be able to reach it.

`spot version --json` identifies the installed build; `server.status` and
`server.version` identify the currently running build. The existing
WebSocket hello/welcome negotiates API revision independently of the
installed version. It is not an automatic updater; selecting a new channel
or version is explicit.

## Native packages and trust

- **Homebrew:** put `Formula/spot.rb` in a tap. The generated formula pins
  the versioned server archive and its SHA-256 for each architecture.
- **APT, DNF/Zypper and pacman:** extract `repositories.tar.gz` into a static
  web root or mirror its directories. Use the `apt` directory with the
  channel as suite and component `main`; use `rpm/CHANNEL/ARCH` as the RPM
  base URL; use `arch/CHANNEL/ARCH` as the server for repository `spot`.
  Each generated tree covers one version on one channel. Publish package
  files before updating the indexes. GitHub Releases asset names are flat
  and cannot directly serve native nested repository URLs.
- **AUR:** publish the generated `aur/` files and `makepkg --printsrcinfo`
  output if an AUR package is desired. The generated `spot-bin` conflicts
  with the native `spot` package.
- **Nix:** run the versioned flake, e.g.
  `nix run https://github.com/rvabraham/spot/releases/download/v0.1.0/spot-nix.tar.gz -- version`.
  The flake pins both nixpkgs and each artifact.
- **FreeBSD:** install the package via `pkg add`; for a native catalog, place
  it in a web tree and run FreeBSD's `pkg repo` with a separately provisioned
  signing key. The assembled Linux repository bundle does not contain a
  FreeBSD catalog. Like Rex, the package leaves its rc service disabled on
  first install and does not restart it on upgrades. To enable it, run
  `sysrc spot_enable=YES` and `service spot start`. Restart it explicitly
  after an upgrade. The FreeBSD build does not support Kitty file or
  shared-memory image transfers; the macOS cross-build does not support
  shared-memory image transfers.
- **Windows:** use the MSI or ZIP directly. The generated WinGet manifest
  directory is for submission or a local manifest install; the generated
  Scoop JSON belongs under a bucket's `bucket/` directory. Spot does not
  publish a WinGet REST service or a Scoop bucket from this workflow.

The installer checks SHA-256 for every downloaded binary/package using
`checksums.txt` over HTTPS. To require authenticated checksums independently
of the mirror, sign this file with a release key, ship the detached signature
as `checksums.txt.sig`, and set `SPOT_RELEASE_KEYRING` to a trusted local
absolute keyring path before running the script. Distribute that keyring
out of band. For native repositories, use
`packaging/repositories.py ... --gpg-key KEY` for signed APT/RPM/Arch indexes
and signed Arch packages; sign RPMs independently before indexing when
requiring RPM package signatures. The CI outputs do not have production
signatures. Zypper's noninteractive install rejects unsigned RPMs; sign
them and provision the trusted public key before installing on openSUSE.
Windows Authenticode and Apple signing/notarization need their own
credentials and provisioning.

## Sparkle

On a Mac, use Sparkle's `sign_update -p` to sign the Developer ID-signed,
notarized, and stapled app archive. Use its signature, the public key
embedded in the app, and the archive's final HTTPS URL:

```sh
python3 packaging/appcast.py Spot.dmg appcast.xml \
  --url https://github.com/rvabraham/spot/releases/download/v0.1.0/Spot.dmg \
  --version 0.1.0 --build 100 --minimum 15.0 --channel stable \
  --signature "$SIGNATURE" --public-key "$PUBLIC_KEY" \
  --sign-update /path/to/Sparkle/bin/sign_update
```

The generator verifies the enclosure before emitting RSS. Use
`--sign-update` for feeds consumed with `SURequireSignedFeed`; do not edit
the result. Sign linked release notes separately or omit them for signed
feeds. Configure the app to allow the chosen `preview` or `snapshot`
channel when selecting its feed. The Go server-import branch has no macOS
GUI binary to sign or feed client to configure.

## Upstream references

Rex documents its [install script][install], [upgrade and downgrade][update],
[Windows source][windows], [pkg repository][freebsd], [server and update
endpoints][privacy], and [macOS channel settings][mac]. The public
[downloads][download] and [change log][changes] are separate from its
[package host][pkg] and [Stable server metadata][metadata]. The public
[Stable Sparkle feed][sparkle] is named by the app's `SUFeedURL`; its
`Info.plist` additionally requires a signed feed and verifies the archive
before extraction. [Rex's AUR package][aur] is community-maintained. The
official Linux distribution also has an Alpine APK path, which this Spot
pipeline does not replicate (use the checked tarball on Alpine).

[install]: https://www.superlogical.com/rex/docs/linux/installation
[update]: https://www.superlogical.com/rex/docs/linux/upgrading
[windows]: https://www.superlogical.com/rex/docs/windows/installation
[freebsd]: https://www.superlogical.com/rex/docs/freebsd/installation
[privacy]: https://www.superlogical.com/rex/docs/security/privacy
[mac]: https://www.superlogical.com/rex/docs/reference/mac-settings
[download]: https://www.superlogical.com/rex/download
[changes]: https://www.superlogical.com/rex/changelog
[pkg]: https://pkgs.superlogical.com/rex/
[metadata]: https://blob.superlogical.com/api/releases/rex/stable
[sparkle]: https://blob.superlogical.com/public/rex-app/stable/appcast.xml
[aur]: https://aur.archlinux.org/packages/rex-bin
