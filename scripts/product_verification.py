"""Isolated product sessions for native scenarios and short exploratory checks."""

import base64
import hashlib
import json
import os
from pathlib import Path
import signal
import struct
import subprocess
import tempfile
import time

from desktop_verification import DesktopState
from native_capture import NativeWindow, command, wait_for, write_json
from wayland_keyboard import Keyboard
from wayland_pointer import Pointer


LIMITS = ["Software Qt Quick on native Wayland; not GPU evidence.",
          "One unrotated output only; no multi-monitor, IME or global shortcut coverage.",
          "Semantic setup and frame delivery do not establish input behavior or visual approval.",
          "Screenshots need a separate visual assessment; no model is invoked by this runner."]
GEOMETRIES = {"normal": (640, 420), "constrained": (520, 360)}
FIXTURE_ID = "ZGVza3RvcA." + base64.urlsafe_b64encode(b"nativeproof-alpha.desktop").decode().rstrip("=")


def png_dimensions(path):
    """Inspect PNG header dimensions, not pixel appearance or full image integrity."""
    with Path(path).open("rb") as stream:
        header = stream.read(24)
    if len(header) != 24 or header[:8] != b"\x89PNG\r\n\x1a\n" or header[12:16] != b"IHDR":
        raise RuntimeError("The capture has no valid PNG header: " + str(path))
    width, height = struct.unpack(">II", header[16:24])
    if width == 0 or height == 0:
        raise RuntimeError("The capture dimensions are empty: " + str(path))
    return width, height


def verified_report(output):
    """Read programmatic evidence, rejecting failed cleanup/handoff or missing captures."""
    output = Path(output)
    report = json.loads((output / "report.json").read_text())
    cleanup = report["cleanup"]
    if (report["status"] != "passed" or not report["checks"]
            or any(check["status"] != "passed" for check in report["checks"])
            or cleanup["status"] != "passed" or not cleanup["child_reaped"]
            or not cleanup["disposable_state_removed"] or report["desktop_handoff"]["status"] != "passed"):
        raise RuntimeError("Verification or desktop cleanup did not pass; inspect " + str(output / "report.json"))
    for capture in report["captures"]:
        if list(png_dimensions(output / capture["image"])) != capture["pixel_size"]:
            raise RuntimeError("Capture dimensions do not match the report: " + capture["image"])
    return report


class ProductWindow(NativeWindow):

    def client(self, title="runix", address=None):
        return super().client(title=title, address=address)

    def settings_client(self, snapshot=None):
        snapshot = snapshot or self.snapshot()
        owned = snapshot.get("settings_window", {})
        if not owned.get("visible"):
            return None
        return self.window_client({"address": owned.get("address"),
                                  "title": owned.get("title") or "runix Settings"})

    def frame(self):
        return self.frame_window("launcher")

    def frame_window(self, window_id):
        key = {"launcher": "rendering", "settings": "settings_window"}.get(window_id)
        if not key:
            raise ValueError("Choose launcher or settings")
        snapshot = self.snapshot()
        if window_id == "settings" and not snapshot["settings_window"]["visible"]:
            raise RuntimeError("Settings is not visible")
        previous = snapshot[key]["frames"] if window_id == "launcher" else snapshot[key]["rendering"]["frames"]
        self.action("render-frame", text=window_id)
        def delivered():
            current = self.snapshot()
            state = current[key] if window_id == "launcher" else current[key]["rendering"]
            return current if state["frames"] > previous else None
        return wait_for(delivered, "a new rendered " + window_id + " frame")

    def search_ready(self, query, count):
        self.focused()
        snapshot = self.snapshot()
        state = snapshot["search"]["state"]
        return snapshot if (snapshot["ready"] and snapshot["screen"] == "search"
                            and state["query"] == query and not state["loading"]
                            and state["generation"] == state["applied_generation"]
                            and state["count"] == count) else None



class ProductSession:
    """Own startup, guarded input, capture, cleanup and an honest evidence report.

    Use as a context manager. Call check() only for observed outcomes; capture()
    records pixels as awaiting review. Exceptions publish a failed report and propagate.
    """

    def __init__(self, binary, output, appearance="dark", geometry="normal", scenario="exploratory"):
        self.binary = Path(binary).resolve(strict=True)
        requested_output = Path(output).absolute()
        self.output = requested_output.parent.resolve() / requested_output.name
        if self.output.is_relative_to(Path(__file__).resolve().parent.parent):
            raise ValueError("Artifact output must be outside the checkout")
        self.appearance = appearance
        self.geometry = geometry
        self.process = None
        self.pointer = None
        self.keyboard = None
        self.temporary = None
        self.log = None
        self.desktop = None
        self.stage = "startup"
        planned = ["startup"]
        if scenario in ("search", "activate", "tooling"):
            planned += ["keyboard_search", "fixture_identity"]
        if scenario in ("activate", "tooling"):
            planned.append("safe_activation")
        if scenario == "tooling":
            planned += ["settings_native_key", "wrong_window_guard", "settings_query_cleared",
                        "settings_native_back", "no_implicit_capture"]
        self.report = dict(format=1, status="incomplete", scenario=scenario,
                           checks=[dict(name=name, status="incomplete") for name in planned], captures=[],
                           requested_appearance=appearance, requested_theme="ikupenov/sonoma-" + appearance + ".json",
                           geometry=geometry, limits=LIMITS, visual_assessment="not_requested",
                           semantic_setup=["Private XDG preferences, catalog and appearance seeded before startup.",
                                           "Owned window focus and geometry set through compositor IPC."])

    def __enter__(self):
        # Do not resolve a symlink at the output leaf or overwrite any prior evidence.
        self.output.mkdir(mode=0o700)
        self._old_handlers = {}
        self._old_umask = os.umask(0o077)
        try:
            for sig in (signal.SIGINT, signal.SIGTERM):
                self._old_handlers[sig] = signal.signal(sig, self._interrupted)
            self._start()
            return self
        except BaseException as error:
            self.__exit__(type(error), error, error.__traceback__)
            raise

    @staticmethod
    def _interrupted(number, frame):
        raise InterruptedError("Verification stopped by signal " + str(number))

    def _start(self):
        if not os.environ.get("WAYLAND_DISPLAY") or os.environ.get("QT_QPA_PLATFORM") == "offscreen":
            raise RuntimeError("Verification needs a native Wayland session")
        self.monitors = json.loads(command("hyprctl", "-j", "monitors"))
        if len(self.monitors) != 1 or self.monitors[0]["transform"] != 0:
            raise RuntimeError("Only one unrotated output is supported; do not change desktop settings")
        monitor = self.monitors[0]
        if monitor.get("disabled") or not monitor.get("dpmsStatus", True):
            raise RuntimeError("The output must be enabled and awake")
        self.report["output"] = {key: monitor[key] for key in ("width", "height", "scale", "transform")}
        version = json.loads(command("hyprctl", "-j", "version"))
        self.report["compositor"] = {key: version.get(key) for key in ("version", "commit")}
        with self.binary.open("rb") as stream:
            self.report["binary_sha256"] = hashlib.file_digest(stream, "sha256").hexdigest()
        self.report["binary"] = str(self.binary)
        self.desktop = DesktopState.capture()
        self.temporary = tempfile.TemporaryDirectory(prefix="runix-product-")
        self.root = Path(self.temporary.name)
        env = os.environ.copy()
        for name in ("CONFIG", "DATA", "STATE", "CACHE"):
            directory = self.root / name.lower()
            directory.mkdir(mode=0o700)
            env["XDG_" + name + "_HOME"] = str(directory)
        empty = self.root / "empty"
        empty.mkdir(mode=0o700)
        env.update(XDG_DATA_DIRS=str(empty), XDG_CONFIG_DIRS=str(empty),
                   QT_QPA_PLATFORM="wayland", QT_QUICK_BACKEND="software", QT_QUICK_CONTROLS_STYLE="Basic",
                   QT_SCALE_FACTOR="1", QT_SCALE_FACTOR_ROUNDING_POLICY="PassThrough")
        for key in ("QT_SCREEN_SCALE_FACTORS", "QT_AUTO_SCREEN_SCALE_FACTOR"):
            env.pop(key, None)
        config = self.root / "config/runix"
        config.mkdir(mode=0o700)
        write_json(config / "config.json", dict(shortcut_onboarding_dismissed=True, appearance=dict(
            mode=self.appearance, light_id="ikupenov/sonoma-light.json", dark_id="ikupenov/sonoma-dark.json",
            improve_contrast=False)))
        self._fixtures()
        self.endpoint = self.root / "debug.sock"
        self.activation = self.root / "activation.sock"
        self.log = (self.output / "product.log").open("w")
        self.process = subprocess.Popen([str(self.binary), "--disable-desktop-integration",
                                         "--activation-socket", str(self.activation),
                                         "--debug-socket", str(self.endpoint)],
                                        cwd=empty, env=env, stdout=self.log, stderr=self.log, start_new_session=True)
        self.window = ProductWindow(self.endpoint, self.process)
        wait_for(lambda: self.process.poll() is not None or (self.endpoint.exists() and self.window.client()),
                 "the owned native product window")
        if self.process.poll() is not None:
            raise RuntimeError("The product exited during startup; inspect product.log")
        self._geometry()
        command("hyprctl", "dispatch", "hl.dsp.focus({window=" + json.dumps(self.selector) + "})")
        wait_for(self.window.ready, "owned compositor focus")
        def ready():
            self.window.focused()
            snapshot = self.window.snapshot()
            return snapshot if snapshot["ready"] and snapshot["screen"] == "search" else None
        wait_for(ready, "product startup and the search screen")
        self.window.frame()
        self.keyboard = Keyboard().__enter__()
        self.report["native_input"] = "Wayland virtual keyboard with a private US keymap; session layout unchanged."
        self.check("startup", "Private native product is ready on the search screen.")

    @property
    def selector(self):
        return "pid:" + str(self.process.pid)

    def _geometry(self):
        width, height = GEOMETRIES[self.geometry]
        selector = json.dumps(self.selector)
        if not self.window.client()["floating"]:
            command("hyprctl", "dispatch", "hl.dsp.window.float({window=" + selector + "})")
            wait_for(lambda: self.window.client()["floating"], "the owned floating window")
        command("hyprctl", "dispatch", "hl.dsp.window.resize({window=" + selector
                + f",x={width},y={height},relative=false" + "})")
        command("hyprctl", "dispatch", "hl.dsp.window.center({window=" + selector + "})")
        previous, since = None, time.monotonic()
        def settled():
            nonlocal previous, since
            client = self.window.client()
            snapshot = self.window.snapshot()
            signature = (tuple(client["at"]), tuple(client["size"]),
                         snapshot["window"]["width"], snapshot["window"]["height"])
            if signature != previous:
                previous, since = signature, time.monotonic()
            return (tuple(client["size"]) == (width, height) and snapshot["rendering"]["frames"] > 0
                    and time.monotonic() - since >= 0.3)
        wait_for(settled, "the selected stable native client geometry")
        client = self.window.client()
        monitor = self.monitors[0]
        x, y = client["at"]
        if not (monitor["x"] <= x and monitor["y"] <= y
                and x + width <= monitor["x"] + monitor["width"] / monitor["scale"]
                and y + height <= monitor["y"] + monitor["height"] / monitor["scale"]):
            raise RuntimeError("The owned client is outside the supported output bounds")

    def _fixtures(self):
        self.launches = self.output / "launches.jsonl"
        helper = self.root / "launch-helper"
        # Fixed bounded helper: no shell, user commands, installed apps or persistent child.
        helper.write_text("#!/usr/bin/python3\nimport json, sys\nwith open(" + repr(str(self.launches))
                          + ", 'a') as stream:\n    stream.write(json.dumps(sys.argv[1:]) + '\\n')\n")
        helper.chmod(0o700)
        directory = self.root / "data/applications"
        directory.mkdir(mode=0o700)
        for suffix, title, comment in (
                ("alpha", "Nativeproof Alpha", ""),
                ("long", "Nativeproof Long Application Name With More Text Than A Narrow Row Can Show", ""),
                ("support", "Nativeproof Support", "Long supporting text " * 12)):
            entry = ("[Desktop Entry]\nType=Application\nName=" + title + "\nComment=" + comment
                     + '\nExec="' + str(helper) + '" ' + suffix + '\nTerminal=false\n')
            (directory / ("nativeproof-" + suffix + ".desktop")).write_text(entry)

    def check(self, name, detail):
        result = dict(name=name, status="passed", detail=detail)
        existing = next((check for check in self.report["checks"] if check["name"] == name), None)
        if existing is not None:
            existing.update(result)
        else:
            self.report["checks"].append(result)

    def wait_state(self, predicate, description):
        """Return the first snapshot satisfying a read-only predicate, not an input action."""
        self.stage = "waiting for " + description

        def observed():
            snapshot = self.window.snapshot()
            return snapshot if predicate(snapshot) else None

        return wait_for(observed, description)

    def expect(self, name, predicate, description):
        """Record an outcome only after observing it; a failed wait remains incomplete."""
        existing = next((check for check in self.report["checks"] if check["name"] == name), None)
        pending = dict(name=name, status="incomplete", detail=description)
        if existing is None:
            self.report["checks"].append(pending)
        else:
            existing.update(pending)
        snapshot = self.wait_state(predicate, description)
        self.check(name, description)
        return snapshot

    def key(self, key, ctrl=False, alt=False, shift=False, *, window=None):
        self.stage = "native keyboard input"
        if window is None:
            self.window.focused()
        else:
            _, client = self.window._target_window(self.window.snapshot(), window)
            self.window.focused(client)
        self.keyboard.press(key, ctrl=ctrl, alt=alt, shift=shift)

    def click(self, target):
        """Click a fully visible enabled control; never acquire or repair native focus."""
        self.stage = "native pointer click " + target
        snapshot = self.window.snapshot()
        control = next((entry for entry in snapshot["controls"] if entry["id"] == target), None)
        if (control is None or not control.get("enabled") or not control.get("in_view")
                or control.get("clipped", True)):
            raise RuntimeError("The pointer target is not enabled and fully visible: " + target)
        window_id = control.get("window_id")
        _, client = self.window._target_window(snapshot, window_id)
        self.window.focused(client)
        bounds = control["bounds"]
        x = bounds["x"] + bounds["width"] / 2
        y = bounds["y"] + bounds["height"] / 2
        if self.pointer is None:
            self.pointer = Pointer().__enter__()
        # A compositor warp can leave virtual-device coordinates stale. Stay inside
        # the target: a window corner can lie outside its rounded input region.
        resync_x, resync_y = x, y
        if bounds["width"] >= bounds["height"]:
            resync_x -= bounds["width"] / 4
        else:
            resync_y -= bounds["height"] / 4
        self.stage = "native pointer resync " + target
        self.window.point_at(self.pointer, self.monitors, resync_x, resync_y, window_id, snapshot)
        self.stage = "native pointer target " + target
        self.window.point_at(self.pointer, self.monitors, x, y, window_id, snapshot)
        self.window.focused(client)
        self.stage = "native pointer press " + target
        try:
            self.pointer.button(True)
        finally:
            # A press may open another window. Always release, including on input errors.
            self.pointer.button(False)

    def search(self, query="nativeproof", count=3):
        self.stage = "native keyboard search"
        if not query.isascii() or not query.isalpha() or not query.islower():
            raise ValueError("Native query input supports lowercase ASCII letters only")
        # Semantic focus is setup; query content is delivered only through native keyboard input.
        self.window.focused()
        self.window.action("search-query", "focus")
        self.report["semantic_setup"].append("Search textbox focused; no semantic query replacement.")
        self.key("a", ctrl=True)
        for letter in query:
            self.key(letter)
        snapshot = wait_for(lambda: self.window.search_ready(query, count),
                            f"native query {query!r} with {count} settled results")
        self.check("keyboard_search", "Native keys produced the requested query and completed result model.")
        return snapshot

    def capture(self, name="search", window="launcher"):
        self.stage = "native capture " + window
        if window not in ("launcher", "settings"):
            raise ValueError("Choose launcher or settings")
        if not name or any(char not in "abcdefghijklmnopqrstuvwxyz0123456789-_" for char in name):
            raise ValueError("Capture names use lowercase letters, digits, hyphens and underscores")
        image = self.output / (name + ".png")
        if image.exists():
            raise FileExistsError("Capture already exists: " + str(image))
        before = self.window.snapshot()
        client = self.window.client() if window == "launcher" else self.window.settings_client(before)
        if not client:
            raise RuntimeError("The selected product window is not mapped: " + window)
        self.window.focused(client)
        snapshot = self.window.frame_window(window)
        self.window.focused(client)
        client = self.window.client(address=client.get("address"), title=client.get("title"))
        if not client:
            raise RuntimeError("The selected product window is no longer mapped: " + window)
        x, y = client["at"]
        width, height = client["size"]
        command("grim", "-g", f"{x},{y} {width}x{height}", str(image))
        self.window.focused(client)
        write_json(self.output / (name + ".json"), snapshot)
        target = snapshot["window"] if window == "launcher" else snapshot["settings_window"]
        rendering = snapshot["rendering"] if window == "launcher" else target["rendering"]
        self.report["captures"].append(dict(image=image.name, snapshot=name + ".json",
            status="awaiting_visual_assessment", window=target, rendering=rendering,
            pixel_size=list(png_dimensions(image)),
            compositor_bounds=dict(at=client["at"], size=client["size"])))
        return snapshot

    def activate(self, mode):
        self.stage = "native " + mode + " activation"
        snapshot = self.window.snapshot()
        state = snapshot["search"]["state"]
        if (state["selected_id"] != FIXTURE_ID or state["loading"] or not state["activation_enabled"]
                or state["generation"] != state["applied_generation"]):
            raise RuntimeError("The exact safe fixture is not selected and ready")
        if self.launches.exists():
            raise RuntimeError("A fixture ran before the activation check")
        if mode == "keyboard":
            self.key("Return", window="launcher")
        elif mode == "pointer":
            self.click("search-primary-action")
        else:
            raise ValueError("Activation mode must be keyboard or pointer")
        def launched():
            snapshot = self.window.snapshot()
            return snapshot if self.launches.exists() and not snapshot["window"]["visible"] else None
        snapshot = wait_for(launched, "the harmless helper and hidden product window")
        if self.launches.read_text().splitlines() != ['["alpha"]']:
            raise RuntimeError("Expected exactly one launch of the alpha fixture")
        wait_for(lambda: not self.window.client(), "the unmapped product client after launch")
        write_json(self.output / "after-launch.json", snapshot)
        self.check("safe_activation", "Native " + mode + " input ran only the alpha helper once and hid the window.")

    def __exit__(self, kind, error, traceback):
        cleanup_errors = []
        if error:
            self.report["failure"] = dict(stage=self.stage, message=str(error))
            if self.process and self.process.poll() is None and self.endpoint.exists():
                try:
                    write_json(self.output / "failure-snapshot.json", self.window.snapshot())
                except Exception as diagnostic_error:
                    self.report["failure"]["snapshot_error"] = str(diagnostic_error)
        try:
            if self.pointer:
                self.pointer.close()
        except Exception as cleanup_error:
            cleanup_errors.append(str(cleanup_error))
        try:
            if self.keyboard:
                self.keyboard.close()
        except Exception as cleanup_error:
            cleanup_errors.append(str(cleanup_error))
        try:
            if self.process:
                if self.process.poll() is None:
                    self.process.terminate()
                    try:
                        self.process.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        self.process.kill()
                        self.process.wait(timeout=5)
                # This session created its own process group; never target unrelated children.
                try:
                    os.killpg(self.process.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
                if any(check["name"] == "safe_activation" and check["status"] == "passed"
                       for check in self.report["checks"]):
                    if self.launches.read_text().splitlines() != ['["alpha"]']:
                        raise RuntimeError("The final helper record is not exactly one alpha launch")
        except Exception as cleanup_error:
            cleanup_errors.append(str(cleanup_error))
        try:
            if self.log:
                self.log.close()
            if self.temporary:
                root = Path(self.temporary.name)
                self.temporary.cleanup()
                if root.exists():
                    raise RuntimeError("Disposable product state remains")
        except Exception as cleanup_error:
            cleanup_errors.append(str(cleanup_error))
        if self.desktop is not None:
            self.report["desktop_handoff"] = self.desktop.restore(self.process.pid if self.process else None)
            if self.report["desktop_handoff"]["status"] != "passed":
                cleanup_errors.extend(self.report["desktop_handoff"]["errors"] or ["Desktop handoff did not complete"])
        else:
            self.report["desktop_handoff"] = dict(status="not_started")
        for sig, handler in self._old_handlers.items():
            signal.signal(sig, handler)
        self.report["cleanup"] = dict(status="failed" if cleanup_errors else "passed", errors=cleanup_errors,
                                       child_reaped=self.process is None or self.process.poll() is not None,
                                       disposable_state_removed=self.temporary is None or not Path(self.temporary.name).exists())
        incomplete = any(check["status"] != "passed" for check in self.report["checks"])
        self.report["status"] = "failed" if error or cleanup_errors or incomplete else "passed"
        self.report["status_scope"] = "Programmatic checks only; visual approval is separate."
        try:
            write_json(self.output / "report.json", self.report)
            lines = ["# Product verification", "", "Programmatic status: " + self.report["status"], "",
                     "Scenario: " + self.report["scenario"], ""]
            lines += ["- " + check["status"].upper() + ": " + check.get("detail", check["name"])
                      for check in self.report["checks"]]
            if error:
                lines += ["- FAILED/INCOMPLETE at " + self.stage + ": " + str(error)]
            lines += ["- Cleanup: " + self.report["cleanup"]["status"]] + ["- " + item for item in cleanup_errors]
            lines += ["- Desktop handoff: " + self.report["desktop_handoff"]["status"]]
            lines += ["", "## Screenshots awaiting visual assessment", ""]
            lines += ["- " + item["image"] for item in self.report["captures"]]
            lines += ["", "## Coverage limits", ""] + ["- " + item for item in LIMITS]
            (self.output / "report.md").write_text("\n".join(lines) + "\n")
        finally:
            os.umask(self._old_umask)
        if (cleanup_errors or incomplete) and not error:
            raise RuntimeError("Verification is incomplete or cleanup failed; inspect report.json")
        return False


def run_scenario(session, scenario, activation, *, capture=False):
    session.search()

    def fixtures_visible(snapshot):
        state = snapshot["search"]["state"]
        rows = snapshot["search"]["visible_rows"]
        return (state["selected_id"] == FIXTURE_ID and state["count"] == 3 and len(rows) == 3
                and any(row["key"] == FIXTURE_ID and row["selected"] for row in rows))

    session.expect("fixture_identity", fixtures_visible,
                   "All three fixture rows are visible; the exact alpha identity is selected.")
    if scenario == "tooling":
        _tooling_checks(session)
    if capture:
        session.capture()
    if scenario in ("activate", "tooling"):
        session.activate(activation)


def _tooling_checks(session):
    """Exercise the runner through real product controls, not another subprocess harness."""
    def query(snapshot):
        return next(control["value"] for control in snapshot["controls"] if control["id"] == "settings-search")

    session.window.action("settings-open")
    session.report["semantic_setup"].append("Settings opened and its search field focused as semantic setup.")
    session.wait_state(lambda state: state["settings_window"]["visible"] and state["settings_window"]["active"],
                       "Settings visible and active")
    session.window.action("settings-search", "focus")
    session.key("a", window="settings")
    session.expect("settings_native_key", lambda state: query(state) == "a",
                   "Native keys changed the actual Settings search field.")
    try:
        session.key("b", window="launcher")
    except RuntimeError as error:
        if "input focus" not in str(error):
            raise
    else:
        raise RuntimeError("Wrong-window keyboard input was not rejected")
    session.expect("wrong_window_guard", lambda state: query(state) == "a",
                   "Wrong-window input was rejected without changing Settings search.")
    session.key("a", ctrl=True, window="settings")
    session.key("Backspace", window="settings")
    session.expect("settings_query_cleared", lambda state: query(state) == "",
                   "Native Ctrl+A and Backspace cleared the transient query.")
    session.click("settings-back")
    session.expect("settings_native_back", lambda state: not state["settings_window"]["visible"],
                   "A native pointer click closed clean Settings.")
    session.wait_state(lambda state: state["launcher"]["active"], "Launcher active after Settings closed")
    if session.report["captures"]:
        raise RuntimeError("Interaction-only operations unexpectedly captured pixels")
    session.check("no_implicit_capture", "Interaction assertions completed without an implicit screenshot.")
