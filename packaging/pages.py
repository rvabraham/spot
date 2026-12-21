#!/usr/bin/env python3
import argparse
import base64
import json
import re
import shutil
import subprocess
import tarfile
import tempfile
import urllib.error
import urllib.request
import xml.etree.ElementTree as ET
from pathlib import Path
from urllib.parse import urlsplit

from appcast import appcast, verify, write_feed
from build import HELPER_ARCHIVE, HELPER_METADATA, HOST, RELEASE, VERSION, channel_for, digest
from manifests import brew_cask, manifests
from repositories import repositories

CHANNELS = ("stable", "preview", "snapshot")
PACKAGE_ASSETS = {
    f"spot-linux-{arch}.{kind}"
    for arch in ("amd64", "arm64")
    for kind in ("deb", "rpm", "pkg.tar.zst")
}


def read(url):
    with urllib.request.urlopen(url, timeout=60) as response:
        return response.read()


def download(url, target):
    with urllib.request.urlopen(url, timeout=60) as response, target.open("wb") as stream:
        shutil.copyfileobj(response, stream)


def published_tags():
    for page in range(1, 1001):
        releases = json.loads(read(
            f"https://api.github.com/repos/{HOST.removeprefix('https://github.com/')}"
            f"/releases?per_page=100&page={page}"
        ))
        for release in releases:
            if not release["draft"]:
                yield release["tag_name"]
        if len(releases) < 100:
            return


def select(tags):
    latest = {}
    for tag in tags:
        version = tag.removeprefix("v")
        match = VERSION.fullmatch(version)
        if not tag.startswith("v") or not match:
            continue
        channel = channel_for(version)
        order = tuple(int(match[i] or 0) for i in (1, 2, 3, 5))
        if channel not in latest or latest[channel][0] < order:
            latest[channel] = (order, version)
    return {channel: latest[channel][1] for channel in CHANNELS if channel in latest}


def load_release(version, base):
    url = f"{base}/v{version}"
    release = json.loads(read(f"{url}/release.json"))
    if release["version"] != version or release["channel"] != channel_for(version):
        raise ValueError(f"metadata for v{version} has an inconsistent version or channel")
    for asset in release["artifacts"]:
        name = asset["filename"]
        if name != f"spot-{asset['os']}-{asset['arch']}.{asset['format']}" or Path(name).name != name:
            raise ValueError(f"invalid release filename {name!r}")
        asset["downloadUrl"] = f"{url}/{name}"
    return url, release


def publish_helper_catalog(channel, version, url, stage, pointer, signing_key):
    try:
        metadata = json.loads(read(f"{url}/{HELPER_METADATA}"))
    except urllib.error.HTTPError as err:
        if err.code == 404:
            return
        raise
    archive = stage / HELPER_ARCHIVE.format("universal")
    download(f"{url}/{archive.name}", archive)
    write_helper_catalog(channel, version, url, archive, metadata, pointer, signing_key)


def write_helper_catalog(channel, version, url, archive, metadata, pointer, signing_key):
    if not signing_key:
        raise ValueError("configure the server helper catalog signing key")
    minimum, maximum, checksum = (metadata[k] for k in ("min_api_revision", "max_api_revision", "sha256"))
    if type(minimum) is not int or type(maximum) is not int or not 0 < minimum <= maximum:
        raise ValueError("invalid server helper API range")
    if not re.fullmatch(r"[0-9a-f]{64}", checksum):
        raise ValueError("invalid server helper SHA-256")
    archive_url = f"{url}/{archive.name}"
    parsed = urlsplit(archive_url)
    if (parsed.scheme != "https" or not parsed.hostname or parsed.username is not None
            or not archive_url.isascii() or any(ord(ch) <= 32 or ord(ch) == 127 for ch in archive_url)):
        raise ValueError("server helper URLs must be HTTPS without credentials")
    if digest(archive) != checksum:
        raise ValueError(f"checksum mismatch for v{version}/{archive.name}")
    payload = "\n".join(
        ("spot-server-helper-v1", channel, version, str(minimum), str(maximum), archive_url, checksum, "")
    ).encode("utf-8")
    with tempfile.TemporaryDirectory() as tmp:
        path = Path(tmp) / "payload"
        path.write_bytes(payload)
        signature = subprocess.check_output(
            ["openssl", "pkeyutl", "-sign", "-rawin", "-inkey", signing_key, "-in", path]
        )
    if len(signature) != 64:
        raise ValueError("expected a 64-byte Ed25519 catalog signature")
    catalog = dict(version=version, min_api_revision=minimum, max_api_revision=maximum,
                   url=archive_url, sha256=checksum, ed25519_signature=base64.b64encode(signature).decode("ascii"))
    pointer.mkdir(parents=True, exist_ok=True)
    (pointer / "server-helper.json").write_text(json.dumps(catalog, indent=2) + "\n")


def pages(versions, output, base, key=None, sparkle_key=None, sparkle_signing_key=None, helper_signing_key=None):
    if not versions:
        raise ValueError("no published versioned releases to mirror")
    output.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(Path(__file__).with_name("install.sh"), output / "install.sh")
    # Stable releases can ship the CLI without a signed macOS GUI archive.
    combined = ET.Element("rss", version="2.0")
    feed_channel = ET.SubElement(combined, "channel")
    ET.SubElement(feed_channel, "title").text = "Spot for Mac"
    for channel, version in versions.items():
        url, release = load_release(version, base)
        assets = {a["filename"]: a for a in release["artifacts"]}
        if missing := PACKAGE_ASSETS.difference(assets):
            raise ValueError(f"v{version} is missing packages: {', '.join(sorted(missing))}")
        pointer = output / f"channel-{channel}"
        pointer.mkdir()
        (pointer / "version.txt").write_text(f"{version}\n")
        (pointer / "release.json").write_text(json.dumps(release, indent=2) + "\n")
        shutil.copyfile(output / "install.sh", pointer / "install.sh")
        manifests(release, output / "manifests" / channel)

        with tempfile.TemporaryDirectory() as tmp:
            stage = Path(tmp)
            for name in sorted(PACKAGE_ASSETS):
                path = stage / name
                download(assets[name]["downloadUrl"], path)
                if digest(path) != assets[name]["sha256"]:
                    raise ValueError(f"checksum mismatch for v{version}/{name}")
            repositories(stage, output, channel, key)
            publish_helper_catalog(channel, version, url, stage, pointer, helper_signing_key)

            try:
                sparkle = json.loads(read(f"{url}/sparkle.json"))
            except urllib.error.HTTPError as err:
                if err.code != 404:
                    raise
                continue
            if not sparkle_key or not sparkle_signing_key:
                raise ValueError("configure Sparkle public and signing keys to publish app updates")
            name = sparkle["filename"]
            if Path(name).name != name or Path(name).suffix not in {".dmg", ".zip"}:
                raise ValueError("invalid Sparkle archive filename")
            archive = stage / name
            archive_url = f"{url}/{name}"
            download(archive_url, archive)
            verify(archive, sparkle["signature"], sparkle_key)
            feed = appcast(archive, archive_url, version, sparkle["build"], channel,
                           sparkle["signature"], minimum=sparkle.get("minimumSystemVersion"))
            write_feed(feed, pointer / "appcast.xml", sparkle_signing_key, sparkle_key)
            if archive.suffix == ".dmg":
                brew_cask(output, channel, version, sparkle["build"], archive_url, digest(archive))
            feed_channel.append(feed.find("./channel/item"))

    ET.indent(combined)
    write_feed(ET.ElementTree(combined), output / "appcast.xml", sparkle_signing_key, sparkle_key)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="Build the Spot GitHub Pages distribution tree.")
    parser.add_argument("output", type=Path)
    parser.add_argument("--release-base", default=RELEASE)
    parser.add_argument("--tag", action="append", help="published release tag (repeatable); defaults to discovery on GitHub")
    parser.add_argument("--gpg-key", help="optional signing key already in the local GPG keyring")
    parser.add_argument("--sparkle-public-key")
    parser.add_argument("--sparkle-signing-key", type=Path)
    parser.add_argument("--helper-signing-key", type=Path)
    parser.add_argument("--helper-inputs", type=Path, help="build only the helper catalog from local release assets")
    args = parser.parse_args()
    base = args.release_base.rstrip("/")
    if args.helper_inputs:
        versions = select(args.tag or [])
        if len(args.tag or []) != 1 or not versions:
            parser.error("--helper-inputs requires one valid --tag")
        channel, version = next(iter(versions.items()))
        root = args.helper_inputs
        write_helper_catalog(channel, version, f"{base}/v{version}", root / HELPER_ARCHIVE.format("universal"),
                             json.loads((root / HELPER_METADATA).read_text()), args.output / f"channel-{channel}",
                             args.helper_signing_key)
    else:
        pages(select(args.tag if args.tag is not None else published_tags()), args.output.resolve(),
              base, args.gpg_key, args.sparkle_public_key, args.sparkle_signing_key, args.helper_signing_key)
