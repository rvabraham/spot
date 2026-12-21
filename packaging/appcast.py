#!/usr/bin/env python3
import argparse
import base64
import subprocess
import tempfile
import xml.etree.ElementTree as ET
from datetime import datetime, timezone
from email.utils import format_datetime
from pathlib import Path
from urllib.parse import urlsplit

from build import run

SPARKLE = "http://www.andymatuschak.org/xml-namespaces/sparkle"
ET.register_namespace("sparkle", SPARKLE)
SIGNING_PREFIX = b"<!-- sparkle-signatures:\n"
SIGNING_WARNING = (
    b"<!-- sparkle-sign-warning:\n"
    b"IMPORTANT: This file was signed for Sparkle; modifications require re-signing.\n"
    b"-->\n"
)


def verify(archive, signature, public_key):
    raw_key = base64.b64decode(public_key, validate=True)
    raw_sig = base64.b64decode(signature, validate=True)
    if len(raw_key) != 32 or len(raw_sig) != 64:
        raise ValueError("expected Sparkle's base64 Ed25519 public key and enclosure signature")
    with tempfile.TemporaryDirectory() as stage:
        key, sig = Path(stage) / "public.der", Path(stage) / "signature"
        key.write_bytes(bytes.fromhex("302a300506032b6570032100") + raw_key)
        sig.write_bytes(raw_sig)
        run("openssl", "pkeyutl", "-verify", "-rawin", "-pubin", "-keyform", "DER",
            "-inkey", key, "-sigfile", sig, "-in", archive)


def verify_feed(path, public_key):
    content, marker, block = path.read_bytes().rpartition(SIGNING_PREFIX)
    if not marker or not block.endswith(b"-->\n"):
        raise ValueError("missing Sparkle feed signature")
    fields = dict(line.split(b": ", 1) for line in block[:-4].splitlines())
    if int(fields[b"length"]) != len(content):
        raise ValueError("invalid Sparkle feed content length")
    with tempfile.TemporaryDirectory() as stage:
        unsigned = Path(stage) / "appcast.xml"
        unsigned.write_bytes(content)
        verify(unsigned, fields[b"edSignature"], public_key)


def write_feed(feed, path, signing_key=None, public_key=None):
    xml = ET.tostring(feed.getroot(), encoding="utf-8", xml_declaration=True)
    if not signing_key:
        path.write_bytes(xml)
        return
    if not public_key:
        raise ValueError("Sparkle feed signing requires the application's public key")
    declaration, body = xml.split(b"\n", 1)
    content = declaration + b"\n" + SIGNING_WARNING + body + b"\n"
    with tempfile.TemporaryDirectory() as stage:
        unsigned = Path(stage) / "appcast.xml"
        unsigned.write_bytes(content)
        signature = subprocess.check_output([
            "openssl", "pkeyutl", "-sign", "-rawin", "-inkey", signing_key, "-in", unsigned,
        ])
        encoded = base64.b64encode(signature)
        verify(unsigned, encoded, public_key)
    path.write_bytes(content + SIGNING_PREFIX + b"edSignature: " + encoded +
                     f"\nlength: {len(content)}\n-->\n".encode())


def appcast(archive, url, version, build, channel, signature, notes=None, minimum=None):
    if urlsplit(url).scheme != "https" or (notes and urlsplit(notes).scheme != "https"):
        raise ValueError("appcast URLs must use HTTPS")
    if build < 1 or channel not in {"stable", "preview", "snapshot"}:
        raise ValueError("expected a positive numeric build and a supported channel")
    media_type = {".dmg": "application/x-apple-diskimage", ".zip": "application/zip"}.get(archive.suffix)
    if not media_type:
        raise ValueError("Sparkle archive must be a DMG or ZIP")
    if len(base64.b64decode(signature, validate=True)) != 64:
        raise ValueError("invalid Sparkle Ed25519 signature")

    feed = ET.Element("rss", version="2.0")
    metadata = ET.SubElement(feed, "channel")
    ET.SubElement(metadata, "title").text = "Spot for Mac"
    item = ET.SubElement(metadata, "item")
    ET.SubElement(item, "title").text = f"Spot {version}"
    ET.SubElement(item, "pubDate").text = format_datetime(datetime.now(timezone.utc), usegmt=True)
    if channel != "stable":
        ET.SubElement(item, f"{{{SPARKLE}}}channel").text = channel
    if notes:
        ET.SubElement(item, f"{{{SPARKLE}}}releaseNotesLink").text = notes
    if minimum:
        ET.SubElement(item, f"{{{SPARKLE}}}minimumSystemVersion").text = minimum
    ET.SubElement(item, "enclosure", {
        "url": url, "type": media_type, "length": str(archive.stat().st_size),
        f"{{{SPARKLE}}}version": str(build), f"{{{SPARKLE}}}shortVersionString": version,
        f"{{{SPARKLE}}}edSignature": signature,
    })
    ET.indent(feed)
    return ET.ElementTree(feed)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("archive", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--url", required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--build", required=True, type=int)
    parser.add_argument("--channel", default="stable", choices=("stable", "preview", "snapshot"))
    parser.add_argument("--signature", required=True, help="base64 output of Sparkle sign_update -p")
    parser.add_argument("--public-key", required=True, help="the application's SUPublicEDKey")
    parser.add_argument("--notes")
    parser.add_argument("--minimum")
    signer = parser.add_mutually_exclusive_group()
    signer.add_argument("--sign-update", help="path to Sparkle's sign_update tool; signs the generated XML")
    signer.add_argument("--signing-key", type=Path, help="Ed25519 private key in PEM format")
    args = parser.parse_args()
    verify(args.archive, args.signature, args.public_key)
    feed = appcast(args.archive, args.url, args.version, args.build, args.channel, args.signature, args.notes, args.minimum)
    write_feed(feed, args.output, args.signing_key, args.public_key)
    if args.sign_update:
        run(args.sign_update, args.output)
