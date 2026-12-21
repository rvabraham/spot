"""Preview revision-57 replies for the changed public descriptors."""

import json
import re
import time


CHANGED_DESCRIPTORS = (
    "block.close", "block.event", "block_creator.list", "client.keymap", "client.set_label",
    "client.set_script", "client.undo_close", "com.superlogical.terminal.format",
    "com.superlogical.terminal.program_resume_records", "data.connect", "server.status",
    "server.tailscale.disable", "server.tailscale.enable", "server.tailscale.login",
    "server.tailscale.logout", "server.tailscale.rename", "session.attach", "session.bootstrap",
    "session.close_window", "session.describe_block", "session.destroy", "session.focus_direction",
    "session.list_blocks", "session.new_block", "session.transfer_window", "session.view",
    "target.complete", "target.resolve",
)


def probe_preview(control, fixture, created, root, screen):
    results = {}
    session = created["session_id"]
    initial = created["initial_windows"][0]
    window, block = initial["window_id"], initial["block_ids"][0]

    def normalize(value):
        if isinstance(value, dict):
            obj = {k: normalize(v) for k, v in value.items()}
            if isinstance(value.get("window_id"), str) and value.get("label") == f"Window {value['window_id'][-8:]}":
                obj["label"] = "Window <id suffix>"
            return obj
        if isinstance(value, list):
            return [normalize(v) for v in value]
        if isinstance(value, str):
            value = value.replace(str(root), "<root>")
            value = re.sub(r"\b[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\b", "<id>", value)
            return re.sub(r"\b\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z\b", "<time>", value)
        return value

    def invoke(peer, row, method, **kwargs):
        value = peer.call(method, **kwargs)
        response = fixture.calls[-1]
        if response["exit"]:
            result = {"error": json.loads(response["stderr"])["error"]}
        else:
            result = {"result": json.loads(response["stdout"])}
            if method == "server.status" and isinstance(result["result"], dict):
                result["result"].pop("pid", None)
            if method == "session.bootstrap":
                result["result"]["server_status"].pop("pid", None)
            if method == "client.keymap":
                config = result["result"].get("config", {})
                if config.get("path") in {str(root / product / "init.lua") for product in ("rex", "spot")}:
                    config["path"] = str(root / "<product>" / "init.lua")
        results[row] = normalize(result)
        return value

    bindings = {"actions": [], "defaults": [], "overrides": []}
    selectors = {"session_id": session, "block_id": block}
    method_revisions = {
        "com.superlogical.audio.status": 40,
        "server.plugin_restart": 44,
        "com.superlogical.fs.drag": 49,
        "com.superlogical.terminal.drop": 49,
        "com.superlogical.fs.drop": 52,
    }
    for method, since in method_revisions.items():
        with control().connect(fixture, api_revision=since - 1) as peer:
            invoke(peer, f"{method}-revision", method)

    with control().connect(fixture, api_revision=57) as peer:
        def replay(method, **kwargs):
            return invoke(peer, method, method, **kwargs)

        replay("session.bootstrap", event_scope="session", preferred_session_id=session)
        replay("session.attach", session_id=session)
        replay("session.view", session_id=session)
        replay("session.list_blocks", session_id=session)
        replay("session.describe_block", **selectors)
        replay("block_creator.list")
        replay("target.complete", kinds=["block", "window"], prefix="s", context={"block_id": block})
        replay("target.resolve", kinds=["block"], queries=["shell", "not-a-block"], scope={"session": "smoke"})
        replay("client.keymap", **bindings)
        replay("client.set_label", label="parity-client")
        replay("client.set_script", scripts=[])
        replay("com.superlogical.terminal.format", **selectors, args={})
        replay("com.superlogical.terminal.program_resume_records", **selectors, args={})
        replay("block.event", **selectors, event={"type": "focus", "payload": {"action": "in"}})
        replay("data.connect", **selectors, data_ref_id="terminal", subprotocol="rex.data.terminal.v1")
        replay("session.focus_direction", session_id=session, direction="right", wrap=True)
        replay("server.status")
        for mode in ("disable", "enable", "login", "logout", "rename"):
            kwargs = {"hostname": "parity"} if mode == "rename" else {}
            if mode == "enable":
                kwargs = {"outbound": True, "control_url": "invalid"}
            replay("server.tailscale." + mode, **kwargs)
        replay("server.plugin_restart", name="parity-missing")
        invoke(peer, "server.plugin_restart-empty", "server.plugin_restart", name="")
        audio = peer.call("session.new_block", session_id=session, flavor="com.superlogical.audio.microphone")
        if audio:
            peer.call("session.own_block", session_id=session, block_ids=[audio["block_id"]], mode="take")
            for _ in range(20):
                status = replay("com.superlogical.audio.status", session_id=session, block_id=audio["block_id"], args={})
                if not status or not any(problem["code"] == "starting" for problem in status.get("problems") or []):
                    break
                time.sleep(.02)
        else:
            results["com.superlogical.audio.status"] = "audio block creation failed"
        fs = peer.call("session.new_block", session_id=session, flavor="com.superlogical.fs.browser",
                       options={"working_dir": str(root)})
        if fs:
            fs_selectors = {"session_id": session, "block_id": fs["block_id"]}
            replay("com.superlogical.fs.drag", **fs_selectors, args={"at": {"x": 0, "y": 0}})
            replay("com.superlogical.fs.drop", **fs_selectors, args={"items": [{"kind": "data", "data": "eA=="}]})
            source = root / "source"
            source.mkdir()
            marker = source / "drop-source"
            marker.write_text("parity drop\n")
            name = "drop-copied"
            invoke(peer, "com.superlogical.fs.drop-local", "com.superlogical.fs.drop", **fs_selectors,
                   args={"items": [{"kind": "file", "path": str(marker), "name": name}]})
            copied = root / name
            results["com.superlogical.fs.drop-effect"] = copied.exists() and copied.read_bytes() == marker.read_bytes()
        else:
            for name in ("com.superlogical.fs.drag", "com.superlogical.fs.drop", "com.superlogical.fs.drop-local"):
                results[name] = "file browser creation failed"
            results["com.superlogical.fs.drop-effect"] = False
        replay("com.superlogical.terminal.drop", **selectors, args={})
        invoke(peer, "com.superlogical.terminal.drop-data", "com.superlogical.terminal.drop", **selectors,
               args={"items": [{"kind": "data", "data": "eA=="}]})
        local_file = root / "drop-marker"
        local_file.touch()
        invoke(peer, "com.superlogical.terminal.drop-local", "com.superlogical.terminal.drop", **selectors,
               args={"items": [{"kind": "file", "path": str(local_file)}]})
        for _ in range(20):
            if "drop-marker" in screen():
                results["com.superlogical.terminal.drop-effect"] = True
                break
            time.sleep(.02)
        else:
            results["com.superlogical.terminal.drop-effect"] = False

        new = replay("session.new_block", session_id=session, flavor="com.superlogical.terminal.shell", label="parity-detached")
        replay("block.close", session_id=session, block_id=new["block_id"] if new else block, undoable=True)
        replay("client.undo_close")
        replay("session.transfer_window", session_id=session, window_id=window, to_session_id=session)
        other = peer.call("session.new", label="parity-disposable", layout={"block": {"flavor": "com.superlogical.terminal.shell"}})
        if other and other.get("initial_windows"):
            other_id = other["session_id"]
            replay("session.close_window", session_id=other_id, window_id=other["initial_windows"][0]["window_id"])
            replay("session.destroy", session_id=other_id)
        else:
            replay("session.close_window", session_id=session)
            replay("session.destroy", session_id="session:01234567-89ab-7def-8123-456789abcdef")
    return results
