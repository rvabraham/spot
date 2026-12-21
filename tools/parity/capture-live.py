import argparse
import csv
import json
import pathlib
import re
import subprocess


APPS = {"rex": "com.superlogical.rex", "before": "com.rvabraham.spot", "after": "com.rvabraham.spot"}
MODES = ("dark-classic", "dark-glass", "light-classic", "light-glass")


def validate_ax_geometry(node):
    if "frame" not in node:
        raise ValueError("AX dump is missing frame fields; rebuild live-window.swift")
    has_frame = node["frame"] is not None
    for child in node["children"]:
        has_frame = validate_ax_geometry(child) or has_frame
    return has_frame


def capture(args, directory):
    bundle = APPS[args.phase]
    directory.mkdir(parents=True, exist_ok=True)
    prefix = directory / args.phase
    paths = [prefix.with_suffix(ext) for ext in (".png", ".window.png", ".ax.json", ".bounds.json")]
    if any(path.exists() for path in paths):
        raise ValueError(f"Capture already exists: {prefix}")
    anchor = [str(dimension) for dimension in args.anchor_size or ()]
    frame = json.loads(subprocess.check_output([args.window_tool, "bounds", bundle, *anchor]))
    ax = subprocess.check_output([args.window_tool, "ax", bundle], text=True)
    if not validate_ax_geometry(json.loads(ax)):
        raise ValueError("AX dump has no measured element frames")
    region = ",".join(str(frame[key]) for key in ("x", "y", "width", "height"))
    subprocess.run(["screencapture", "-x", "-R", region, paths[0]], check=True)
    subprocess.run(["screencapture", "-x", "-o", "-l", str(frame["id"]), paths[1]], check=True)
    paths[2].write_text(ax)
    paths[3].write_text(json.dumps(frame, indent=2) + "\n")


def compare(args):
    writer = csv.writer(args.output)
    writer.writerow(("mode", "state", "before_delta_e_gt_3_pct", "before_ssim",
                     "after_delta_e_gt_3_pct", "after_ssim"))
    for directory in sorted(args.root.glob("*/*")):
        if not directory.is_dir() or directory.parent.name not in MODES:
            continue
        row = [directory.parent.name, directory.name]
        reference = (args.reference_root / directory.relative_to(args.root) if args.reference_root else directory) / "rex.png"
        for phase in ("before", "after"):
            candidate = directory / f"{phase}.png"
            if args.reference_root and candidate.is_file() and not reference.is_file():
                raise ValueError(f"Missing pinned reference: {reference}")
            if not (reference.is_file() and candidate.is_file()):
                row += ["", ""]
                continue
            frames = [json.loads(path.with_suffix(".bounds.json").read_text())
                      for path in (reference, candidate)]
            if any(frames[0][key] != frames[1][key] for key in ("x", "y", "width", "height")):
                raise ValueError(f"Frame mismatch: {reference}, {candidate}")
            diff = directory / f"{phase}.diff.png"
            diff.unlink(missing_ok=True)
            result = subprocess.check_output(
                [args.comparator, "--perceptual", reference, candidate, diff], text=True
            )
            match = re.fullmatch(r"DeltaE2000 > 3: \d+/\d+ \(([\d.]+)%\); SSIM: (-?[\d.]+)\n", result)
            if not match:
                raise ValueError(f"Unexpected comparison output: {result}")
            row += list(match.groups())
        writer.writerow(row)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("root", type=pathlib.Path)
    commands = parser.add_subparsers(dest="command", required=True)
    capture_cmd = commands.add_parser("capture")
    capture_cmd.add_argument("window_tool")
    capture_cmd.add_argument("mode", choices=MODES)
    capture_cmd.add_argument("state")
    capture_cmd.add_argument("phase", choices=APPS)
    capture_cmd.add_argument("--anchor-size", nargs=2, type=int, metavar=("WIDTH", "HEIGHT"))
    compare_cmd = commands.add_parser("compare")
    compare_cmd.add_argument("comparator")
    compare_cmd.add_argument("output", type=argparse.FileType("w"))
    compare_cmd.add_argument("--reference-root", type=pathlib.Path,
                             help="Use Rex captures from this fixed baseline instead of the candidate root")
    args = parser.parse_args()
    if args.command == "capture":
        if not re.fullmatch(r"[a-z0-9-]+", args.state):
            parser.error("State must contain only lowercase letters, numbers and hyphens")
        capture(args, args.root / args.mode / args.state)
    else:
        compare(args)


if __name__ == "__main__":
    main()
