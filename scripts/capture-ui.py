#!/usr/bin/env python3
"""Capture real runix laboratory controls on native Hyprland Wayland."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time

sys.dont_write_bytecode = True

from wayland_pointer import Pointer
from native_capture import NativeWindow, command, ipc, wait_for, write_json
from current_product_fixture import initialize_product_settings


THEMES = {
    "sonoma-dark": ("ikupenov/sonoma-dark.json", "dark"),
    "sonoma-light": ("ikupenov/sonoma-light.json", "light"),
    "brutalist-dark": ("degouville/brutalist-dark.json", "dark"),
    "brutalist-light": ("degouville/brutalist-light.json", "light"),
    "mocha": ("catppuccin-org/catppuccin-mocha.json", "dark"),
    "latte": ("catppuccin-org/catppuccin-latte.json", "light"),
    "solarised": ("daniel/gradient-solarised.json", "light"),
    "alpenglow": ("dannyseidel/alpenglow.json", "dark"),
    "low-contrast": (None, "dark"),
    "impossible-gradient": (None, "dark"),
}
STATES = {
    "default": "gallery-search", "hover": "gallery-action", "pressed": "gallery-action",
    "focus": "gallery-action", "disabled": "gallery-disabled", "readonly": "gallery-readonly",
    "checked": "gallery-checked", "error": "gallery-error", "busy": "gallery-busy",
    "popup": "gallery-selection", "menu": "gallery-menu", "dialog": "gallery-dialog",
    "popover": "gallery-popover", "tooltip": "gallery-tooltip", "notes": "gallery-notes",
    "actions-panel": "gallery-context-actions",
    "radio": "gallery-radio-selected", "switch": "gallery-switch-on", "slider": "gallery-slider",
    "status": "gallery-status", "loading": "gallery-loading", "empty": "gallery-empty",
    "recorder": "gallery-recorder", "tags": "gallery-tag",
    "diagnostics": "gallery-inspection",
    "selected": None, "virtualized": None, "table": None, "form": None, "geometry": None,
    "detail": None,
}
REVISION = "1298a944166d53d59e6211609366cbfdd08da623"


def fixture(config, name):
    colors = dict.fromkeys(("background", "backgroundSecondary", "text", "selection", "loader",
                           "red", "orange", "yellow", "green", "blue", "purple", "magenta"), "#202020")
    if name == "impossible-gradient":
        colors.update(background="#000000", backgroundSecondary="#FFFFFF")
    value = dict(version=1, name="Private " + name, appearance="dark", colors=colors)
    data = json.dumps(value).encode()
    digest = hashlib.sha256(data).hexdigest()
    directory = config / "runix/themes/imports"
    directory.mkdir(parents=True)
    (directory / (digest + ".json")).write_bytes(data)
    return "imports/" + digest + ".json"


class Lab(NativeWindow):
    def __init__(self, path, process, detail_capture=False, scale=1.0):
        super().__init__(path, process)
        self.detail_capture = detail_capture
        self.detail_active = False
        self.detail_geometry = (round(640 * scale), round(420 * scale))
        self.detail_placed = False

    def snapshot(self):
        if not self.detail_capture:
            return super().snapshot()
        targets = ["capture-status", "appearance-status", "context-actions-toggle", "screen-back"]
        if self.detail_active:
            targets += ["detail-specimen", "detail-identifier", "detail-identifier-copy",
                        "detail-unbroken", "detail-unbroken-copy", "detail-source", "detail-source-copy", "detail-link"]
        snapshots = [ipc(self.path, "snapshot", target=target) for target in targets]
        result = snapshots[0]
        result["controls"] = [control for snapshot in snapshots for control in snapshot["controls"]]
        result["snapshot_scope"] = "targeted-detail-controls-nonatomic"
        return result

    def geometry_ready(self):
        if self.detail_capture:
            return self.detail_geometry_ready()
        client = self.client()
        snapshot = self.snapshot()
        status = next(entry["model"] for entry in snapshot["controls"] if entry["id"] == "capture-status")
        if status["resize_status"].startswith("Hyprland resize failed:"):
            raise RuntimeError(status["resize_status"])
        signature = (tuple(client["at"]), tuple(client["size"]), snapshot["window"]["width"],
                     snapshot["window"]["height"], status["resize_status"])
        now = time.monotonic()
        if signature != getattr(self, "_geometry", None):
            self._geometry, self._geometry_since = signature, now
        return (status["resize_status"].startswith("Hyprland command accepted")
                and status["frame_swapped"] and now - self._geometry_since >= 0.3)

    def detail_geometry_ready(self):
        if not self.detail_placed:
            selector = json.dumps("pid:" + str(self.process.pid))
            if not self.client()["floating"]:
                command("hyprctl", "dispatch", "hl.dsp.window.float({window=" + selector + "})")
                wait_for(lambda: self.client()["floating"], "the owned floating laboratory window")
            width, height = self.detail_geometry
            command("hyprctl", "dispatch", "hl.dsp.window.resize({window=" + selector
                    + f",x={width},y={height},relative=false" + "})")
            command("hyprctl", "dispatch", "hl.dsp.window.center({window=" + selector + "})")
            self.detail_placed = True
        client = self.client()
        snapshot = self.snapshot()
        status = next(entry["model"] for entry in snapshot["controls"] if entry["id"] == "capture-status")
        signature = (tuple(client["at"]), tuple(client["size"]), snapshot["window"]["width"],
                     snapshot["window"]["height"])
        now = time.monotonic()
        if signature != getattr(self, "_geometry", None):
            self._geometry, self._geometry_since = signature, now
        return (tuple(client["size"]) == self.detail_geometry and status["frame_swapped"]
                and now - self._geometry_since >= 0.3)

    def frame(self):
        controls = self.controls()
        previous = controls["capture-status"]["model"]["frames"]
        self.action("capture-status", "activate")
        return wait_for(lambda: self.snapshot_after(previous), "a rendered frame")

    def snapshot_after(self, previous):
        snapshot = self.snapshot()
        status = next(entry for entry in snapshot["controls"] if entry["id"] == "capture-status")
        return snapshot if status["model"]["frames"] > previous else None


def prepare(lab, state, pointer, monitors):
    target = STATES[state]
    lab.action("gallery-mode")
    lab.frame()
    lab.point(pointer, monitors)
    if target:
        lab.action("gallery-scroll", "scroll", target)
        lab.frame()
        if state in ("hover", "pressed", "popup", "menu", "dialog", "popover", "tooltip", "actions-panel"):
            lab.point(pointer, monitors, target)
            if state != "hover":
                lab.focused()
                pointer.button(True)
                if state != "pressed":
                    pointer.button(False)
        elif state in ("focus", "error"):
            lab.action(target, "focus")
            lab.key("Tab")
            lab.key("Tab", "SHIFT")
        elif state == "readonly":
            lab.action(target, "focus")
            lab.action(target, "select")
    elif state in ("selected", "virtualized"):
        lab.action("search-mode")
        wait_for(lambda: not lab.controls()["results"]["model"]["state"]["loading"], "search results")
        lab.action("results", "select", "150" if state == "virtualized" else "2")
        lab.action("query", "focus")
        lab.key("Down")
        lab.point(pointer, monitors)
    elif state == "table":
        lab.action("table-mode")
        lab.frame()
        lab.action("table", "select", "9000")
        lab.action("table", "focus")
        lab.key("Down")
    elif state == "form":
        lab.action("form-mode")
        lab.action("form-name", "focus")
        lab.key("Return", "CTRL")
    elif state == "detail":
        lab.action("detail-mode")
        lab.detail_active = True
        lab.frame()
    elif state == "geometry":
        lab.action("geometry-open")
    return target


def capture(args):
    if os.environ.get("QT_QPA_PLATFORM") == "offscreen" or not os.environ.get("WAYLAND_DISPLAY"):
        raise RuntimeError("Capture needs a native Wayland session")
    output = Path(args.output).resolve()
    output.mkdir(mode=0o700)  # Never overwrite an earlier evidence directory.
    binary = Path(args.lab).resolve(strict=True)
    monitors = json.loads(command("hyprctl", "-j", "monitors"))
    if len(monitors) != 1 or monitors[0]["transform"] != 0:
        raise RuntimeError("This capture recipe supports one unrotated output; do not change desktop settings")
    compositor = json.loads(command("hyprctl", "-j", "version"))
    with tempfile.TemporaryDirectory(prefix="runix-capture-") as temporary:
        root = Path(temporary)
        env = os.environ.copy()
        for name in ("CONFIG", "DATA", "STATE", "CACHE"):
            directory = root / name.lower()
            directory.mkdir()
            env["XDG_" + name + "_HOME"] = str(directory)
        empty = root / "empty"
        empty.mkdir()
        env.update(XDG_DATA_DIRS=str(empty), QT_QPA_PLATFORM="wayland", QT_QUICK_BACKEND="software",
                   QT_SCALE_FACTOR=str(args.scale))
        env.pop("QT_SCREEN_SCALE_FACTORS", None)
        identity, appearance = THEMES[args.theme]
        if identity is None:
            identity = fixture(root / "data", args.theme)
        initialize_product_settings(binary, root, env, appearance, identity, extra_args=())
        endpoint = root / "debug.sock"
        with (output / "lab.log").open("w") as log:
            args_window = [] if args.state == "detail" else ["--hyprland-window"]
            process = subprocess.Popen([str(binary), *args_window, "--debug-socket", str(endpoint),
                                        "--activation-socket", str(root / "activation.sock")],
                                       cwd=empty, env=env, stdout=log, stderr=log)
            try:
                lab = Lab(endpoint, process, detail_capture=args.state == "detail", scale=args.scale)
                wait_for(lambda: endpoint.exists() and lab.client(), "the mapped native laboratory window")
                wait_for(lab.geometry_ready, "settled native window geometry")
                command("hyprctl", "dispatch", "hl.dsp.focus({window="
                        + json.dumps("pid:" + str(process.pid)) + "})")
                wait_for(lambda: endpoint.exists() and lab.ready(), "the focused native laboratory window")
                lab.action("gallery-mode")
                lab.frame()
                lab.action("appearance-" + appearance, "select", identity)
                lab.action("appearance-mode", "select", appearance)
                if args.correction == "on":
                    lab.action("appearance-contrast")
                status = lab.controls()["appearance-status"]["model"]
                if status["active_id"] != identity or status["error"]:
                    raise RuntimeError("The requested theme was not applied")
                with Pointer() as pointer:
                    target = prepare(lab, args.state, pointer, monitors)
                    before = lab.controls()
                    if args.switch_theme:
                        identity, appearance = THEMES[args.switch_theme]
                        lab.action("appearance-" + appearance, "select", identity)
                        lab.action("appearance-mode", "select", appearance)
                    if args.toggle_correction:
                        lab.action("appearance-contrast")
                    # Allow native popup transitions/tooltips to settle, then require a fresh frame.
                    time.sleep(0.7)
                    snapshot = lab.frame()
                    lab.focused()
                    controls = {entry["id"]: entry for entry in snapshot["controls"]}
                    effective = controls["appearance-status"]["model"]
                    if effective["active_id"] != identity or effective["error"]:
                        raise RuntimeError("The live appearance choice was not applied")
                    if args.state in ("selected", "virtualized", "table"):
                        owner = "table" if args.state == "table" else "results"
                        if before[owner]["model"]["state"]["selected_id"] != controls[owner]["model"]["state"]["selected_id"]:
                            raise RuntimeError("The selected record changed during capture")
                        expected_index = {"selected": 3, "virtualized": 151, "table": 9001}[args.state]
                        if controls[owner]["model"]["state"]["selected_index"] != expected_index:
                            raise RuntimeError("Native keyboard input did not move the selection")
                        if owner == "results":
                            rows = controls[owner]["model"]["visible_rows"]
                            if not any(row["selected"] and not row["hovered"] for row in rows):
                                raise RuntimeError("The persistent selection is not visible away from the pointer")
                        elif not any(cell["row"] == expected_index for cell in controls[owner]["model"]["visible_cells"]):
                            raise RuntimeError("The selected table row is outside the viewport")
                    if args.state in ("hover", "pressed", "focus", "error"):
                        model = controls[target]["model"]
                        required = "pressed" if args.state == "pressed" else "hovered" if args.state == "hover" else "focused"
                        if not model[required]:
                            raise RuntimeError("Real input did not reach the requested state: " + required)
                    if args.state in ("popup", "menu", "dialog", "popover", "tooltip", "actions-panel"):
                        if not controls[target]["model"]["popup_open"]:
                            raise RuntimeError("Real input did not open the requested overlay")
                    if args.state == "focus" and not controls[target]["model"]["visual_focus"]:
                        raise RuntimeError("Keyboard traversal did not show the focus ring")
                    if args.state == "disabled" and controls[target]["enabled"]:
                        raise RuntimeError("The disabled specimen is enabled")
                    if args.state == "readonly" and not controls[target]["model"]["read_only"]:
                        raise RuntimeError("The read-only specimen is editable")
                    if args.state in ("checked", "busy") and not controls[target]["model"][args.state]:
                        raise RuntimeError("The specimen did not reach the requested state")
                    if args.state == "geometry" and not controls["geometry-popup"]["model"]["opened"]:
                        raise RuntimeError("The geometry popup did not open")
                    if args.state == "form" and not controls["form-status"]["model"]["errors"]:
                        raise RuntimeError("Native submission did not show validation errors")
                    client = lab.client()
                    x, y = client["at"]
                    width, height = client["size"]
                    image = output / "native.png"
                    command("grim", "-g", f"{x},{y} {width}x{height}", str(image))
                    write_json(output / "snapshot.json", snapshot)
                    write_json(output / "capture.json", dict(
                        format=1, theme=identity, upstream_revision=REVISION if identity[0:8] != "imports/" else None,
                        fixture=args.theme if identity.startswith("imports/") else None,
                        state=args.state, requested_theme=args.theme, switch_theme=args.switch_theme,
                        requested_scale=args.scale,
                        correction=effective["preferences"]["improve_contrast"],
                        toggle_correction=args.toggle_correction, screenshot=str(image),
                        evidence="native-wayland-real-input" if args.state in
                        ("hover", "pressed", "focus", "error", "popup", "menu", "dialog", "popover", "tooltip", "actions-panel", "selected", "virtualized", "table")
                        else "native-wayland-semantic-fixture-supplementary",
                        renderer=controls["capture-status"]["model"], window=snapshot["window"],
                        appearance=controls["appearance-status"]["model"],
                        compositor={key: compositor.get(key) for key in ("version", "commit")},
                        output={key: monitors[0][key] for key in ("name", "scale", "width", "height", "transform")},
                        compositor_bounds={"at": client["at"], "size": client["size"]},
                        binary_sha256=hashlib.sha256(binary.read_bytes()).hexdigest()))
            finally:
                process.terminate()
                try:
                    process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()
    print(output / "capture.json")


if __name__ == "__main__":
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--lab", required=True, help="Absolute path to the built ui-lab binary")
    parser.add_argument("--output", required=True, help="New private artifact directory; must not exist")
    parser.add_argument("--theme", choices=THEMES, default="sonoma-dark")
    parser.add_argument("--correction", choices=("off", "on"), default="off")
    parser.add_argument("--state", choices=STATES, default="default")
    parser.add_argument("--scale", type=float, choices=(1.0, 1.5, 2.0), default=1.0,
                        help="Process-local Qt interface scale for the isolated laboratory")
    parser.add_argument("--switch-theme", choices=[key for key, value in THEMES.items() if value[0]],
                        help="Change the theme live after preparing the state")
    parser.add_argument("--toggle-correction", action="store_true", help="Toggle correction with the state active")
    arguments = parser.parse_args()
    try:
        capture(arguments)
    except (OSError, RuntimeError, ValueError, KeyError, StopIteration, subprocess.SubprocessError) as error:
        parser.exit(1, f"Capture failed: {error}\n")
