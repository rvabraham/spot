#!/usr/bin/env python3
import argparse
import hashlib
import io
import json
import os
import plistlib
import re
import shutil
import subprocess
import tarfile
import tempfile
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
HOST = "https://github.com/rvabraham/spot"
RELEASE = HOST + "/releases/download"
VERSION = re.compile(r"(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-(preview|snapshot)\.(0|[1-9]\d*))?", re.ASCII)
DESCRIPTION = "Spot terminal multiplexer server and CLI"
SYSTEMD = ROOT / "packaging/systemd"
PERSONAL = ROOT / "server/internal/install"


def run(*args, **kwargs):
    subprocess.run(args, check=True, **kwargs)


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def add_text(archive, name, value):
    data = value.encode()
    member = tarfile.TarInfo(name)
    member.size = len(data)
    archive.addfile(member, io.BytesIO(data))


def add_binary(archive, binary, name, group="root"):
    member = archive.gettarinfo(str(binary), name)
    member.name = name
    member.uid = member.gid = 0
    member.uname, member.gname = "root", group
    member.mode = 0o755
    with binary.open("rb") as stream:
        archive.addfile(member, stream)


def add_alias(archive, dirname, group="root"):
    member = tarfile.TarInfo(dirname + "/spot-open")
    member.type = tarfile.SYMTYPE
    member.linkname = "spot"
    member.mode = 0o777
    member.uname, member.gname = "root", group
    archive.addfile(member)


def systemd_files(kind="arch"):
    files = {
        "usr/lib/systemd/system/spot.service": (SYSTEMD / "spot.service").read_text(),
        "usr/lib/systemd/system/spot.socket": (SYSTEMD / "spot.socket").read_text(),
        "usr/lib/systemd/system/spot-login-server.service": (SYSTEMD / "spot-login-server.service").read_text(),
        "usr/lib/systemd/system/spot-login-server.socket": (SYSTEMD / "spot-login-server.socket").read_text(),
        "usr/lib/systemd/user/spot.service": (PERSONAL / "personal.service").read_text().replace(
            "@SPOT_EXECUTABLE@", "/usr/bin/spot"),
        "usr/lib/systemd/user/spot.socket": (PERSONAL / "personal.socket").read_text(),
        "usr/lib/sysusers.d/spot.conf": (SYSTEMD / "sysusers.conf").read_text(),
        "usr/lib/tmpfiles.d/spot.conf": (SYSTEMD / "tmpfiles.conf").read_text(),
        "etc/spot/accounts.jsonc": (SYSTEMD / "accounts.jsonc").read_text(),
    }
    if kind == "rpm":
        for family in ("redhat", "suse"):
            files[f"usr/share/spot/pam.d/spot-login-server.{family}"] = (SYSTEMD / f"pam.{family}").read_text()
    else:
        files["etc/pam.d/spot-login-server"] = (SYSTEMD / f"pam.{kind}").read_text()
    return files


def shell_function(name, file):
    return f"{name}() {{\n" + (SYSTEMD / file).read_text() + "}\n"


def arch_hooks():
    return (
        shell_function("_spot_configure", "postinstall.sh")
        + "post_install() { _spot_configure install; }\n"
        + "post_upgrade() { _spot_configure upgrade; }\n"
        + shell_function("pre_remove", "preremove.sh")
    )


def deb(out, binary, arch, version, stage):
    root = stage / "deb"
    (root / "DEBIAN").mkdir(parents=True)
    (root / "usr/bin").mkdir(parents=True)
    (root / "DEBIAN/control").write_text(
        f"Package: spot\nVersion: {version}\nArchitecture: {arch}\n"
        f"Maintainer: Spot maintainers\nHomepage: {HOST}\nDescription: {DESCRIPTION}\n"
    )
    shutil.copy2(binary, root / "usr/bin/spot")
    (root / "usr/bin/spot-open").symlink_to("spot")
    (root / "DEBIAN/conffiles").write_text("/etc/spot/accounts.jsonc\n/etc/pam.d/spot-login-server\n")
    for name, contents in systemd_files("debian").items():
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(contents)
    scripts = {
        "postinst": shell_function("configure_spot", "postinstall.sh") + (
            'if [ "$1" = configure ]; then\n'
            '    if [ -n "${2:-}" ]; then configure_spot upgrade; else configure_spot install; fi\n'
            'fi\n'
        ),
        "prerm": shell_function("remove_spot", "preremove.sh") + (
            'if [ "$1" = remove ]; then remove_spot; fi\n'
        ),
        "postrm": 'if [ -d /run/systemd/system ]; then systemctl daemon-reload || true; fi\n',
    }
    for name, contents in scripts.items():
        script = root / "DEBIAN" / name
        script.write_text("#!/bin/sh\n" + contents)
        script.chmod(0o755)
    run("dpkg-deb", "--root-owner-group", "--build", root, out)


def rpm(out, binary, arch, version, stage):
    target = {"amd64": "x86_64", "arm64": "aarch64"}[arch]
    num, _, pre = version.partition("~")
    units = stage / "systemd"
    for name, contents in systemd_files("rpm").items():
        path = units / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(contents)
    run(
        "rpmbuild", "-bb", "--target", target, "--define", f"_topdir {stage / 'rpm'}",
        "--define", f"spot_binary {binary}", "--define", f"spot_version {num}",
        "--define", f"spot_units {units}", "--define", f"spot_hooks {SYSTEMD}",
        "--define", f"spot_release {'0.' + pre if pre else '1'}", ROOT / "packaging/spot.spec",
    )
    shutil.copy2(next((stage / "rpm/RPMS").rglob("*.rpm")), out)


def archpkg(out, binary, arch, version, stage):
    target = {"amd64": "x86_64", "arm64": "aarch64"}[arch]
    package = stage / "arch.tar"
    with tarfile.open(package, "w", format=tarfile.PAX_FORMAT) as archive:
        add_text(archive, ".PKGINFO", (
            f"pkgname = spot\npkgbase = spot\npkgver = {version}-1\npkgdesc = {DESCRIPTION}\n"
            f"url = {HOST}\npackager = Spot maintainers\nsize = {binary.stat().st_size}\narch = {target}\n"
            "backup = etc/spot/accounts.jsonc\nbackup = etc/pam.d/spot-login-server\n"
        ))
        add_binary(archive, binary, "usr/bin/spot")
        add_alias(archive, "usr/bin")
        add_text(archive, ".INSTALL", arch_hooks())
        for name, contents in systemd_files().items():
            add_text(archive, name, contents)
    run("zstd", "-q", "-f", package, "-o", out)


def freebsd(out, binary, arch, version, stage):
    abi, cpu = {"amd64": ("amd64", "x86:64"), "arm64": ("aarch64", "aarch64:64")}[arch]
    rc = ROOT / "packaging/freebsd/spot"
    manifest = dict(
        name="spot", origin="sysutils/spot", version=version, comment=DESCRIPTION,
        desc=DESCRIPTION, maintainer=HOST + "/issues", www=HOST, prefix="/usr/local",
        abi=f"FreeBSD:1[4-9]:{abi}", arch=f"freebsd:1[4-9]:{cpu}",
        flatsize=binary.stat().st_size + rc.stat().st_size, categories=["sysutils"],
    )
    package = stage / "freebsd.tar"
    with tarfile.open(package, "w", format=tarfile.PAX_FORMAT) as archive:
        add_text(archive, "+COMPACT_MANIFEST", json.dumps(manifest))
        owner = dict(uname="root", gname="wheel")
        manifest["files"] = {
            "/usr/local/bin/spot": dict(**owner, perm="0755", sum="1$" + digest(binary)),
            "/usr/local/bin/spot-open": dict(**owner, perm="0777", symlink_target="spot",
                                            sum="1$" + hashlib.sha256(b"spot").hexdigest()),
            "/usr/local/etc/rc.d/spot": dict(**owner, perm="0755", sum="1$" + digest(rc)),
        }
        manifest["scripts"] = {
            hook: rc.with_name(hook + ".sh").read_text()
            for hook in ("pre-install", "post-install", "pre-deinstall")
        }
        add_text(archive, "+MANIFEST", json.dumps(manifest))
        add_binary(archive, binary, "/usr/local/bin/spot", group="wheel")
        add_alias(archive, "/usr/local/bin", group="wheel")
        add_binary(archive, rc, "/usr/local/etc/rc.d/spot", group="wheel")
    run("zstd", "-q", "-f", package, "-o", out)


def build(args):
    version, out = args.version, args.output.resolve()
    if not VERSION.fullmatch(version):
        raise SystemExit("expected X.Y.Z, X.Y.Z-preview.N, or X.Y.Z-snapshot.N")
    out.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as work:
        stage = Path(work)
        windows = args.os == "windows"
        binary = stage / ("spot.exe" if windows else "spot")
        module = "github.com/rvabraham/spot/server/internal/buildversion"
        run(
            "go", "build", "-trimpath", "-ldflags", f"-s -w -X {module}.version={version}",
            "-o", binary, "./cmd/spot", cwd=ROOT / "server",
            env={**os.environ, "GOOS": args.os, "GOARCH": args.arch, "CGO_ENABLED": "0"},
        )
        name = f"spot-{args.os}-{args.arch}"
        if windows:
            with zipfile.ZipFile(out / (name + ".zip"), "w", zipfile.ZIP_DEFLATED) as archive:
                archive.write(binary, "spot.exe")
                archive.write(binary, "spot-open.exe")
            run(
                "wix", "build", "-arch", {"amd64": "x64", "arm64": "arm64"}[args.arch],
                "-d", f"Binary={binary}", "-d", f"Version={msi_version(version)}",
                "-d", f"Channel={channel_for(version)}", "-o", out / (name + ".msi"),
                ROOT / "packaging/spot.wxs", cwd=stage,
            )
        else:
            with tarfile.open(out / (name + ".tar.gz"), "w:gz") as archive:
                add_binary(archive, binary, "spot")
            native_version = version.replace("-", "~")
            if args.os == "linux":
                deb(out / (name + ".deb"), binary, args.arch, native_version, stage)
                rpm(out / (name + ".rpm"), binary, args.arch, native_version, stage)
                archpkg(out / (name + ".pkg.tar.zst"), binary, args.arch, version.replace("-", "."), stage)
            elif args.os == "freebsd":
                freebsd(out / (name + ".pkg"), binary, args.arch, version.replace("-", "."), stage)


def channel_for(version):
    return version.partition("-")[2].partition(".")[0] or "stable"


HELPER_BUNDLE = "Spot Server.app"
HELPER_EXECUTABLE = Path("Contents/MacOS/spot")
HELPER_LIBRARY = Path("Contents/Frameworks/libghostty-vt.1.dylib")
HELPER_ARCHIVE = "spot-server-macos-{}.zip"
HELPER_METADATA = "server-helper-release.json"


def sign_helper(app):
    run("codesign", "--force", "--sign", "-", app / HELPER_LIBRARY)
    run("codesign", "--force", "--sign", "-", app)
    run("codesign", "--verify", "--deep", "--strict", "--verbose", app)


def macos_helper(args):
    arch, version, output = args.arch, args.version, args.output.resolve()
    if not VERSION.fullmatch(version):
        raise SystemExit("invalid release version")
    output.mkdir(parents=True, exist_ok=True)
    prefix = args.ghostty_prefix.resolve()
    with tempfile.TemporaryDirectory() as work:
        app = Path(work) / HELPER_BUNDLE
        binary, library = app / HELPER_EXECUTABLE, app / HELPER_LIBRARY
        binary.parent.mkdir(parents=True)
        library.parent.mkdir(parents=True)
        shutil.copyfile(prefix / "lib" / library.name, library)
        module = "github.com/rvabraham/spot/server/internal/buildversion"
        run("go", "build", "-trimpath", "-tags", "ghostty", "-ldflags",
            f"-s -w -X {module}.version={version} -linkmode external "
            "-extldflags -Wl,-rpath,@executable_path/../Frameworks",
            "-o", binary, "./cmd/spot", cwd=ROOT / "server",
            env={**os.environ, "GOOS": "darwin", "GOARCH": arch, "CGO_ENABLED": "1",
                 "PKG_CONFIG_PATH": str(prefix / "lib/pkgconfig")})
        info = json.loads(subprocess.check_output([binary, "version", "--json"]))
        if info["rex_version"] != version:
            raise ValueError("helper version does not match the release")
        (app / "Contents/Info.plist").write_bytes(plistlib.dumps(dict(
            CFBundleIdentifier="com.rvabraham.spot.server", CFBundleName="Spot Server",
            CFBundleExecutable="spot", CFBundlePackageType="APPL",
            CFBundleVersion=version.replace("-preview.", ".").replace("-snapshot.", "."),
            CFBundleShortVersionString=version,
            SpotServerMinAPIRevision=max(1, info.get("api_min_revision", 0)),
            SpotServerAPIRevision=info["api_revision"],
        )))
        sign_helper(app)
        run("ditto", "-c", "-k", "--keepParent", app, output / HELPER_ARCHIVE.format(arch))


def macos_helper_catalog_inputs(args):
    output = args.output.resolve()
    with tempfile.TemporaryDirectory() as work:
        stage = Path(work)
        apps = []
        for arch in ("arm64", "amd64"):
            unpacked = stage / arch
            run("ditto", "-x", "-k", output / HELPER_ARCHIVE.format(arch), unpacked)
            apps.append(unpacked / HELPER_BUNDLE)
        plist = Path("Contents/Info.plist")
        info = plistlib.loads((apps[0] / plist).read_bytes())
        if info != plistlib.loads((apps[1] / plist).read_bytes()):
            raise ValueError("macOS helpers disagree on bundle metadata")
        app = stage / HELPER_BUNDLE
        shutil.copytree(apps[0], app)
        for name in (HELPER_EXECUTABLE, HELPER_LIBRARY):
            run("lipo", "-create", *(src / name for src in apps), "-output", app / name)
            run("lipo", "-verify_arch", "arm64", "x86_64", app / name)
        sign_helper(app)
        run(app / HELPER_EXECUTABLE, "version")
        archive = output / HELPER_ARCHIVE.format("universal")
        run("ditto", "-c", "-k", "--keepParent", app, archive)
        metadata = dict(min_api_revision=info["SpotServerMinAPIRevision"],
                        max_api_revision=info["SpotServerAPIRevision"], sha256=digest(archive))
        (output / HELPER_METADATA).write_text(json.dumps(metadata, indent=2) + "\n")


def msi_version(version):
    release, _, prerelease = version.partition("-")
    major, minor, patch = map(int, release.split("."))
    build = int(prerelease.split(".")[1]) if prerelease else patch
    if major > 255 or minor > 255 or build > 65535:
        raise ValueError(f"{version} cannot fit in an MSI ProductVersion")
    return f"{major}.{minor}.{build}"


def index(args):
    version = args.version
    if not VERSION.fullmatch(version):
        raise SystemExit("invalid release version")
    root = args.output
    artifacts = []
    for item in sorted(root.glob("spot-*")):
        match = re.fullmatch(r"spot-(linux|darwin|windows|freebsd)-(amd64|arm64)\.(.+)", item.name)
        if not match:
            continue
        os_name, arch, kind = match.groups()
        artifacts.append(dict(
            os=os_name, arch=arch, format=kind, filename=item.name, size=item.stat().st_size,
            sha256=digest(item), downloadUrl=f"{args.base.rstrip('/')}/v{version}/{item.name}",
        ))
    if not artifacts:
        raise SystemExit("no artifacts to index")
    (root / "checksums.txt").write_text("".join(f"{a['sha256']}  {a['filename']}\n" for a in artifacts))
    data = dict(schemaVersion=1, product="spot", version=version, channel=channel_for(version), artifacts=artifacts)
    (root / "release.json").write_text(json.dumps(data, indent=2) + "\n")


def main():
    parser = argparse.ArgumentParser()
    sub = parser.add_subparsers(dest="command", required=True)
    builder = sub.add_parser("build")
    builder.add_argument("os", choices=("linux", "darwin", "windows", "freebsd"))
    builder.add_argument("arch", choices=("amd64", "arm64"))
    indexer = sub.add_parser("index")
    indexer.add_argument("--base", default=RELEASE)
    for command in (builder, indexer):
        command.add_argument("version")
        command.add_argument("output", type=Path)
    helper = sub.add_parser("macos-helper")
    helper.add_argument("arch", choices=("amd64", "arm64"))
    helper.add_argument("version")
    helper.add_argument("output", type=Path)
    helper.add_argument("ghostty_prefix", type=Path)
    sub.add_parser("macos-helper-catalog-inputs").add_argument("output", type=Path)
    args = parser.parse_args()
    {"build": build, "index": index, "macos-helper": macos_helper,
     "macos-helper-catalog-inputs": macos_helper_catalog_inputs}[args.command](args)


if __name__ == "__main__":
    main()
