"""Render catalog annotations from the shell and GUI result ledgers."""
import hashlib
import json
import re
from collections import Counter
from urllib.parse import quote
ANNOTATION = re.compile(r"(?: — \*\*(?:Shell|GUI): [^*]+\*\* \[[^\]]+\]\([^)]+\))+$")
SHELL_STATUSES = {"pass", "fail", "differs-from-docs", "untested", "platform-only", "requires-client"}
GUI_ALIASES = {
    "Mac · Terminal / Selection · Selection foreground": "Mac · Terminal / Selection · Selection Foreground",
    "Mac · Terminal / Selection · Selection background": "Mac · Terminal / Selection · Selection Background",
}


def row_id(section, line):
    return hashlib.sha256((section + "\0" + line).encode()).hexdigest()[:12]


def ledger(path):
    data = json.loads(path.read_text())
    return data.get("results", data)


def gui_ledger(path):
    rows = json.loads(path.read_text())
    if not isinstance(rows, list):
        raise ValueError(f"Expected a GUI result array in {path}")
    results = {}
    for row in rows:
        key = row["row_id"]
        if not key or key in results:
            raise ValueError(f"Empty or duplicate GUI result ID: {key!r}")
        results[key] = row
    return results


def render(text, shell, gui):
    lines = []
    matched_shell, matched_gui = set(), set()
    section = ""
    for original in text.splitlines():
        line = ANNOTATION.sub("", original)
        if line.startswith("## "):
            section = line[3:]
        if line.startswith("- **"):
            base = line
            key = row_id(section, base)
            if key in shell:
                result = shell[key]
                assert key not in matched_shell and result["status"] in SHELL_STATUSES, key
                if result["status"] in {"pass", "fail", "differs-from-docs"}:
                    assert result["calls"], key
                matched_shell.add(key)
                line += f' — **Shell: {result["status"]}** [{key}](../research/shell-queue-results.json)'
            title = base.removeprefix("- **").split(":**", 1)[0]
            for gui_id in (title, GUI_ALIASES.get(title)):
                if gui_id not in gui:
                    continue
                assert gui_id not in matched_gui, gui_id
                matched_gui.add(gui_id)
                status, evidence = gui[gui_id]["status"], gui[gui_id]["evidence"]
                assert re.fullmatch(r"[a-z][a-z-]*", status), gui_id
                if evidence is None and status == "untested":
                    evidence = "research/gui-queue-results.json"
                assert evidence and not evidence.startswith("/") and ".." not in evidence.split("/"), gui_id
                line += f' — **GUI: {status}** [result](../{quote(evidence, safe="/#")})'
        lines.append(line)
    if missing := shell.keys() - matched_shell:
        raise ValueError(f"Shell result IDs missing from queue: {sorted(missing)}")
    if missing := gui.keys() - matched_gui:
        raise ValueError(f"GUI result IDs missing from queue: {sorted(missing)}")
    for name, rows in (("Shell", shell), ("GUI", gui)):
        if rows:
            print(f"{name} queue:", dict(sorted(Counter(row["status"] for row in rows.values()).items())))
    return "\n".join(lines) + ("\n" if text.endswith("\n") else "")
