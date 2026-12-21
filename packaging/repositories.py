#!/usr/bin/env python3
import argparse
import base64
import gzip
import shutil
import subprocess
import tarfile
from pathlib import Path

from build import add_text, digest, run


def capture(root, *args):
    return subprocess.check_output(args, cwd=root)


def sign(key, source, destination, *options):
    run("gpg", "--batch", "--yes", "--local-user", key, "--output", destination, *options, source)


def repositories(assets, output, channel, key):
    apt = output / "apt"
    pool = apt / "pool" / channel
    pool.mkdir(parents=True)
    for arch, rpm_arch in (("amd64", "x86_64"), ("arm64", "aarch64")):
        deb = assets / f"spot-linux-{arch}.deb"
        version = capture(assets, "dpkg-deb", "-f", deb, "Version").decode().strip()
        shutil.copy2(deb, pool / f"spot_{version}_{arch}.deb")
        dest = apt / f"dists/{channel}/main/binary-{arch}"
        dest.mkdir(parents=True)
        package = dest / "Packages"
        package.write_bytes(capture(apt, "apt-ftparchive", "-a", arch, "packages", f"pool/{channel}"))
        (dest / "Packages.gz").write_bytes(gzip.compress(package.read_bytes(), mtime=0))

        rpm = output / f"rpm/{channel}/{rpm_arch}"
        rpm.mkdir(parents=True)
        shutil.copy2(assets / f"spot-linux-{arch}.rpm", rpm)
        run("createrepo_c", rpm)
        if key:
            sign(key, rpm / "repodata/repomd.xml", rpm / "repodata/repomd.xml.asc", "--armor", "--detach-sign")

        arch_dir = output / f"arch/{channel}/{rpm_arch}"
        arch_dir.mkdir(parents=True)
        pkg = shutil.copy2(assets / f"spot-linux-{arch}.pkg.tar.zst", arch_dir)
        pkg = Path(pkg)
        if key:
            sign(key, pkg, pkg.with_suffix(".zst.sig"), "--detach-sign")
        info = capture(arch_dir, "bsdtar", "-xOf", pkg.name, ".PKGINFO").decode()
        details = dict(line.split(" = ", 1) for line in info.splitlines())
        fields = dict(FILENAME=pkg.name, NAME="spot", BASE="spot", VERSION=details["pkgver"],
                      DESC=details["pkgdesc"], CSIZE=pkg.stat().st_size, ISIZE=details["size"],
                      SHA256SUM=digest(pkg), URL=details["url"], ARCH=details["arch"])
        if key:
            fields["PGPSIG"] = base64.b64encode(pkg.with_suffix(".zst.sig").read_bytes()).decode()
        db = arch_dir / "spot.db"
        with tarfile.open(db, "w:gz") as archive:
            add_text(archive, f"spot-{details['pkgver']}/desc",
                     "".join(f"%{k}%\n{v}\n\n" for k, v in fields.items()))
        if key:
            sign(key, db, db.with_suffix(".db.sig"), "--detach-sign")

    release = apt / "dists" / channel / "Release"
    release.write_bytes(capture(apt, "apt-ftparchive", "-o", "APT::FTPArchive::Release::Origin=Spot",
                                "-o", f"APT::FTPArchive::Release::Codename={channel}",
                                "-o", "APT::FTPArchive::Release::Architectures=amd64 arm64",
                                "-o", "APT::FTPArchive::Release::Components=main",
                                "release", f"dists/{channel}"))
    if key:
        sign(key, release, release.with_name("InRelease"), "--clearsign")
        sign(key, release, release.with_name("Release.gpg"), "--armor", "--detach-sign")
        (output / "spot-archive-keyring.gpg").write_bytes(capture(output, "gpg", "--export", key))
        (output / "spot.asc").write_bytes(capture(output, "gpg", "--armor", "--export", key))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("assets", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("channel", choices=("stable", "preview", "snapshot"))
    parser.add_argument("--gpg-key", help="sign indexes with this available signing key")
    args = parser.parse_args()
    repositories(args.assets.resolve(), args.output.resolve(), args.channel, args.gpg_key)
