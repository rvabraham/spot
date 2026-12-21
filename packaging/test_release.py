import base64
import hashlib
import json
import os
import stat
import subprocess
import tarfile
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch
from urllib.error import HTTPError

from appcast import SPARKLE, appcast, verify, verify_feed, write_feed
from build import arch_hooks, freebsd, index, msi_version, systemd_files
from manifests import manifests
from pages import PACKAGE_ASSETS, pages, select


class ReleaseTest(unittest.TestCase):
    def test_installer_selects_versions_and_checks_hash(self):
        script = Path(__file__).with_name("install.sh").resolve()
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "bin").mkdir()
            curl = root / "bin/curl"
            curl.write_text('#!/bin/sh\ncp "$MIRROR/${6#https://mirror.test/}" "$5"\n')
            curl.chmod(stat.S_IRWXU)
            uname = root / "bin/uname"
            uname.write_text('#!/bin/sh\ncase "$1" in -s) echo Linux;; -m) echo x86_64;; esac\n')
            uname.chmod(stat.S_IRWXU)
            binary = root / "spot"
            home = root / "home"
            env = {**os.environ, "PATH": f"{root / 'bin'}:{os.defpath}", "MIRROR": str(root),
                   "HOME": str(home), "SPOT_RELEASE_KEYRING": ""}
            for version, channel in (("1.0.0", "stable"), ("1.1.0-preview.1", "preview")):
                release, pointer = root / f"v{version}", root / f"channel-{channel}"
                release.mkdir()
                pointer.mkdir()
                (pointer / "version.txt").write_text(version + "\n")
                asset = release / "spot-linux-amd64.tar.gz"
                binary.write_text(f"#!/bin/sh\necho {version}\n")
                with tarfile.open(asset, "w:gz") as archive:
                    archive.add(binary, arcname="spot")
                index(SimpleNamespace(version=version, output=release, base="https://mirror.test"))
                manifests(json.loads((release / "release.json").read_text()), release)
                self.assertIn(hashlib.sha256(asset.read_bytes()).hexdigest(), (release / "Formula/spot.rb").read_text())
            command = ["sh", script, "--user", "--release-base", "https://mirror.test"]
            installed = home / ".local/bin/spot"
            for channel, version in (("stable", "1.0.0"), ("preview", "1.1.0-preview.1"), ("stable", "1.0.0")):
                result = subprocess.run([*command, "--channel", channel], env=env, capture_output=True, text=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(subprocess.check_output([installed], text=True).strip(), version)
            (root / "v1.1.0-preview.1/spot-linux-amd64.tar.gz").write_text("tampered")
            result = subprocess.run([*command, "--channel", "preview"], env=env, capture_output=True, text=True)
            self.assertIn("SHA-256 mismatch", result.stderr)
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(subprocess.check_output([installed], text=True).strip(), "1.0.0")

    def test_homebrew_formula_includes_both_macos_architectures(self):
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp)
            base = "https://github.com/rvabraham/spot/releases/download/v1.0.0"
            release = dict(channel="stable", version="1.0.0", artifacts=[
                dict(os="darwin", arch=arch, format="tar.gz", sha256=sha,
                     downloadUrl=f"{base}/spot-darwin-{arch}.tar.gz")
                for arch, sha in (("amd64", "a" * 64), ("arm64", "b" * 64))
            ])
            manifests(release, output)
            formula = (output / "Formula/spot.rb").read_text()
            self.assertIn(
                f'  on_macos do\n'
                f'    on_intel do\n      url "{base}/spot-darwin-amd64.tar.gz"\n'
                f'      sha256 "{"a" * 64}"\n    end\n'
                f'    on_arm do\n      url "{base}/spot-darwin-arm64.tar.gz"\n'
                f'      sha256 "{"b" * 64}"\n    end\n  end\n',
                formula,
            )

    def test_windows_manifests_include_both_architectures(self):
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp)
            release = dict(channel="preview", version="1.2.3-preview.14", artifacts=[
                dict(os="windows", arch=arch, format=kind, sha256="a" * 64,
                     downloadUrl=f"https://example.test/spot-windows-{arch}.{kind}")
                for arch in ("amd64", "arm64") for kind in ("msi", "zip")
            ])
            manifests(release, output)
            scoop = json.loads((output / "bucket/spot.preview.json").read_text())
            self.assertEqual(set(scoop["architecture"]), {"64bit", "arm64"})
            self.assertIn("license", scoop)
            installer, = output.glob("winget/**/*.installer.yaml")
            for arch in ("x64", "arm64"):
                self.assertIn(f"Architecture: {arch}\n", installer.read_text())
            self.assertEqual(msi_version(release["version"]), "1.2.14")

    def test_pages_selects_channel_versions_and_validates_packages(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            versions = select(["channel-stable", "v1.0.0", "v1.0.2", "v1.1.0-preview.2",
                               "v1.1.0-preview.10", "v1.1.0-snapshot.1"])
            self.assertEqual(versions, {"stable": "1.0.2", "preview": "1.1.0-preview.10",
                                       "snapshot": "1.1.0-snapshot.1"})
            source = root / "v1.0.2"
            source.mkdir()
            for name in {*PACKAGE_ASSETS, "spot-linux-amd64.tar.gz"}:
                (source / name).write_bytes(name.encode())
            base = root.as_uri()
            index(SimpleNamespace(version="1.0.2", output=source, base="https://previous.test"))
            with patch("pages.repositories") as generate:
                # A published CLI-only release has no Sparkle metadata.
                def read_asset(url):
                    if url.endswith("/release.json"):
                        return (source / "release.json").read_bytes()
                    raise HTTPError(url, 404, "Not Found", None, None)

                with patch("pages.read", side_effect=read_asset):
                    pages({"stable": "1.0.2"}, root / "site", base)
                    generate.assert_called_once()
                    site = root / "site"
                    self.assertEqual((site / "channel-stable/version.txt").read_text(), "1.0.2\n")
                    formula = site / "manifests/stable/Formula/spot.rb"
                    self.assertIn('generate_completions_from_executable(bin/"spot", "completion")',
                                  formula.read_text())
                    self.assertIn(f"{base}/v1.0.2/spot-linux-amd64.tar.gz", formula.read_text())
                    self.assertTrue((site / "appcast.xml").is_file())
                    (source / "spot-linux-amd64.deb").write_bytes(b"changed")
                    with self.assertRaisesRegex(ValueError, "checksum mismatch"):
                        pages({"stable": "1.0.2"}, root / "bad", base)

    def test_systemd_package_units_and_hooks(self):
        files = systemd_files()
        self.assertIn("ExecStart=/usr/bin/spot", files["usr/lib/systemd/user/spot.service"])
        self.assertIn("ListenStream=%t/spot/server.sock", files["usr/lib/systemd/user/spot.socket"])
        self.assertIn("User=spot", files["usr/lib/systemd/system/spot.service"])
        self.assertIn("SocketMode=0600", files["usr/lib/systemd/system/spot-login-server.socket"])
        self.assertIn("kill -HUP", files["usr/lib/systemd/system/spot-login-server.service"])
        self.assertIn("system-remote-login", files["etc/pam.d/spot-login-server"])
        self.assertIn("common-account", systemd_files("debian")["etc/pam.d/spot-login-server"])
        self.assertIn("password-auth", systemd_files("rpm")["usr/share/spot/pam.d/spot-login-server.redhat"])
        self.assertEqual(json.loads(files["etc/spot/accounts.jsonc"].split("\n", 3)[3])["accounts"], {})
        hooks = arch_hooks()
        self.assertIn("try-restart spot.service", hooks)
        self.assertIn("try-restart spot.service spot-login-server.service", hooks)
        self.assertNotIn("try-restart spot.socket", hooks)
        self.assertNotIn("systemctl --user", hooks)
        subprocess.run(["sh", "-n"], input=hooks, text=True, check=True)

    def test_freebsd_payload_paths_match_manifest(self):
        with tempfile.TemporaryDirectory() as tmp:
            stage = Path(tmp)
            binary = stage / "spot"
            binary.write_bytes(b"fixture")
            with patch("build.run"):
                freebsd(stage / "spot.pkg", binary, "amd64", "1.0.0", stage)
            with tarfile.open(stage / "freebsd.tar") as archive:
                manifest = json.load(archive.extractfile("+MANIFEST"))
                self.assertEqual(archive.getnames()[2:], list(manifest["files"]))
                self.assertEqual(archive.getmember("/usr/local/bin/spot-open").linkname, "spot")

    def test_appcast_signature(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            key, archive = root / "key.pem", root / "Spot.dmg"
            archive.write_bytes(b"fixture")
            subprocess.run(["openssl", "genpkey", "-algorithm", "Ed25519", "-out", key], check=True)
            public = subprocess.check_output(["openssl", "pkey", "-in", key, "-pubout", "-outform", "DER"])
            signature = subprocess.check_output(["openssl", "pkeyutl", "-sign", "-rawin", "-inkey", key, "-in", archive])
            public = base64.b64encode(public[-32:]).decode()
            signature = base64.b64encode(signature).decode()
            verify(archive, signature, public)
            feed = appcast(archive, "https://example.test/Spot.dmg", "1.2.3", 123, "preview", signature)
            self.assertEqual(feed.findtext(f"./channel/item/{{{SPARKLE}}}channel"), "preview")
            enclosure = feed.find("./channel/item/enclosure")
            self.assertEqual(enclosure.attrib[f"{{{SPARKLE}}}edSignature"], signature)
            self.assertEqual(enclosure.attrib["length"], "7")
            output = root / "appcast.xml"
            write_feed(feed, output, key, public)
            verify_feed(output, public)
            self.assertIn(b"<!-- sparkle-signatures:\nedSignature: ", output.read_bytes())
            output.write_bytes(output.read_bytes().replace(b"Spot for Mac", b"Spot for PC!"))
            with self.assertRaises(subprocess.CalledProcessError):
                verify_feed(output, public)


if __name__ == "__main__":
    unittest.main()
