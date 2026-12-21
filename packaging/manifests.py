#!/usr/bin/env python3
import argparse
import json
import shutil
import tarfile
from pathlib import Path

from build import HOST, DESCRIPTION, arch_hooks, digest, systemd_files

BREW = '''# frozen_string_literal: true

cask "{token}" do
  version "{version},{build}"
  sha256 "{sha256}"

  url {url}
  name "Spot"
  desc "Terminal multiplexer with persistent sessions"
  homepage "https://github.com/rvabraham/spot"

  livecheck do
    url "https://rvabraham.github.io/spot/channel-{channel}/appcast.xml"
    strategy :sparkle
  end

  auto_updates true
  conflicts_with cask: "{conflict}"
  depends_on macos: :sequoia

  app "Spot.app"
  binary "#{appdir}/Spot.app/Contents/Helpers/Spot Server.app/Contents/MacOS/spot"
  generate_completions_from_executable "#{HOMEBREW_PREFIX}/bin/spot", "completion"

  uninstall launchctl: "com.rvabraham.spot.server.*",
            quit:      "com.rvabraham.spot"

  zap trash: [
    "~/.config/spot",
    "~/Library/Application Support/com.rvabraham.spot",
    "~/Library/Application Support/spot",
    "~/Library/Caches/com.rvabraham.spot",
    "~/Library/HTTPStorages/com.rvabraham.spot",
    "~/Library/Preferences/com.rvabraham.spot.plist",
  ]

  caveats <<~EOS
    Spot is ad-hoc signed and is not notarized. If macOS blocks the app,
    run the following after verifying that you downloaded it from the official release:
      xattr -dr com.apple.quarantine "#{appdir}/Spot.app"
  EOS
end
'''

FLAKE = '''{
  description = "Spot terminal multiplexer server and CLI";
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/b6018f87da91d19d0ab4cf979885689b469cdd41";
  outputs = { self, nixpkgs }:
    let
      assets = builtins.fromJSON (builtins.readFile ./sources.json);
    in {
      packages = nixpkgs.lib.mapAttrs (system: asset:
        let pkgs = nixpkgs.legacyPackages.${system};
        in {
          default = pkgs.stdenvNoCC.mkDerivation {
            pname = "spot";
            version = asset.version;
            src = pkgs.fetchurl { inherit (asset) url sha256; };
            sourceRoot = ".";
            installPhase = ''
              install -Dm755 spot "$out/bin/spot"
              ln -s spot "$out/bin/spot-open"
            '';
            dontStrip = true;
              meta = { mainProgram = "spot"; license = pkgs.lib.licenses.mit; };
          };
        }
      ) assets;
    };
}
'''


def write(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(data)


def brew_cask(output, channel, version, build, url, sha256):
    tokens = {"stable": "spot-app", "snapshot": "spot-app@snapshot"}
    if channel not in tokens:
        return
    token = tokens[channel]
    values = dict(token=token, version=version, build=build, channel=channel,
                  conflict=tokens["snapshot" if channel == "stable" else "stable"],
                  url=json.dumps(url).replace("#{", r"\#{"), sha256=sha256)
    if type(build) is not int or build <= 0:
        raise ValueError("Homebrew app build must be a positive integer")
    text = BREW
    for key, value in values.items():
        text = text.replace("{" + key + "}", str(value))
    write(output / "Casks" / f"{token}.rb", text)


def manifests(release, output):
    version, channel = release["version"], release["channel"]
    assets = {(a["os"], a["arch"], a["format"]): a for a in release["artifacts"]}
    get = lambda os, arch, kind: assets.get((os, arch, kind))
    sources = {}
    for os_name in ("darwin", "linux"):
        for arch, nix_cpu in (("amd64", "x86_64"), ("arm64", "aarch64")):
            asset = get(os_name, arch, "tar.gz")
            if asset:
                url, sha = asset["downloadUrl"], asset["sha256"]
                sources[f"{nix_cpu}-{os_name}"] = dict(url=url, sha256=sha, version=version)
    if sources:
        nix = output / "nix"
        write(nix / "flake.nix", FLAKE)
        write(nix / "sources.json", json.dumps(sources, indent=2) + "\n")
        shutil.copyfile(Path(__file__).with_name("flake.lock"), nix / "flake.lock")
        with tarfile.open(output / "spot-nix.tar.gz", "w:gz") as archive:
            archive.add(nix, arcname="spot")

    linux = [get("linux", arch, "tar.gz") for arch in ("amd64", "arm64")]
    if all(linux):
        sources = [f"spot-linux-{a['arch']}.tar.gz::{a['downloadUrl']}" for a in linux]
        aur = output / "aur"
        write(aur / "spot.install", arch_hooks())
        units = {}
        for name, data in systemd_files().items():
            source = name.removeprefix("usr/lib/").replace("/", "-")
            write(aur / source, data)
            units[source] = name
        unit_sources = " ".join(f"'{name}'" for name in units)
        unit_checksums = " ".join(f"'{digest(aur / name)}'" for name in units)
        unit_install = "".join(f'  install -Dm644 "$srcdir/{source}" "$pkgdir/{name}"\n' for source, name in units.items())
        write(aur / "PKGBUILD", (
            f"pkgname=spot-bin\npkgver={version.replace('-', '.')}\npkgrel=1\n"
            f"pkgdesc='{DESCRIPTION}'\nurl='{HOST}'\nlicense=('MIT')\n"
            "arch=('x86_64' 'aarch64')\nprovides=('spot')\nconflicts=('spot')\noptions=('!debug' '!strip')\n"
            "backup=('etc/spot/accounts.jsonc' 'etc/pam.d/spot-login-server')\n"
            f"install=spot.install\nsource=({unit_sources})\nsha256sums=({unit_checksums})\n"
            f"source_x86_64=('{sources[0]}')\nsha256sums_x86_64=('{linux[0]['sha256']}')\n"
            f"source_aarch64=('{sources[1]}')\nsha256sums_aarch64=('{linux[1]['sha256']}')\n"
            'package() {\n  install -Dm755 "$srcdir/spot" "$pkgdir/usr/bin/spot"\n'
            '  ln -s spot "$pkgdir/usr/bin/spot-open"\n'
            + unit_install + "}\n"
        ))

    scoop = {}
    installers = []
    for arch, scoop_arch, winget_arch in (("amd64", "64bit", "x64"), ("arm64", "arm64", "arm64")):
        asset = get("windows", arch, "zip")
        if asset:
            scoop[scoop_arch] = dict(url=asset["downloadUrl"], hash=asset["sha256"])
        asset = get("windows", arch, "msi")
        if asset:
            installers.append((winget_arch, asset))
    suffix = "" if channel == "stable" else "." + channel.capitalize()
    if scoop:
        manifest = dict(version=version, description=DESCRIPTION, homepage=HOST, license="MIT",
                        architecture=scoop, bin=["spot.exe", "spot-open.exe"])
        write(output / ("bucket/spot" + suffix.lower() + ".json"), json.dumps(manifest, indent=2) + "\n")
    if installers:
        package = "Rvabraham.SpotServer" + suffix
        output = output / "winget" / package / version
        header = f"PackageIdentifier: {package}\nPackageVersion: {version}\n"
        manifest_version = "ManifestVersion: 1.6.0\n"
        write(output / f"{package}.yaml",
              header + "DefaultLocale: en-US\nManifestType: version\n" + manifest_version)
        locale = (
            header + "PackageLocale: en-US\nPublisher: Spot\n"
            f"PackageName: Spot Server{(' ' + channel.capitalize()) if suffix else ''}\n"
            f"License: MIT\nShortDescription: {DESCRIPTION}\n"
        )
        write(output / f"{package}.locale.en-US.yaml", locale + "ManifestType: defaultLocale\n" + manifest_version)
        data = header + "InstallerType: wix\nScope: machine\nInstallers:\n"
        for arch, asset in installers:
            data += (f"- Architecture: {arch}\n  InstallerUrl: {asset['downloadUrl']}\n"
                     f"  InstallerSha256: {asset['sha256'].upper()}\n")
        write(output / f"{package}.installer.yaml", data + "ManifestType: installer\n" + manifest_version)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("release", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    manifests(json.loads(args.release.read_text()), args.output)
