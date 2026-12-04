"""Narrow Hyprland desktop snapshot and safe handoff restoration."""

import json
import math

from native_capture import command


CURSOR_TOLERANCE = 1.0


def _json_command(*args):
    return json.loads(command(*args))


def _identity(window):
    if not window or window.get("address") in (None, "") or not window.get("pid"):
        return None
    workspace = window.get("workspace") or {}
    return {"address": str(window["address"]), "pid": int(window["pid"]),
            "workspace": int(workspace["id"])}


class DesktopState:
    def __init__(self, focus, workspace, cursor):
        self.focus = focus
        self.workspace = workspace
        self.cursor = tuple(cursor)

    @classmethod
    def capture(cls):
        monitors = _json_command("hyprctl", "-j", "monitors")
        if len(monitors) != 1 or monitors[0].get("transform", 0) != 0:
            raise RuntimeError("Desktop handoff supports one unrotated output")
        workspace_data = _json_command("hyprctl", "-j", "activeworkspace")
        cursor_data = _json_command("hyprctl", "-j", "cursorpos")
        active = _json_command("hyprctl", "-j", "activewindow")
        workspace = int(workspace_data["id"])
        point = (float(cursor_data["x"]), float(cursor_data["y"]))
        if not all(math.isfinite(value) for value in point):
            raise RuntimeError("Hyprland returned an invalid cursor position")
        focus = _identity(active)
        if focus and focus["workspace"] != workspace:
            raise RuntimeError("Focused window does not belong to the active workspace")
        return cls(focus, workspace, point)

    def restore(self, owned_pid=None):
        result = {"status": "failed", "errors": [], "workspace_unchanged": False,
                  "focus_restored": False, "cursor_restored": False,
                  "cursor_tolerance": CURSOR_TOLERANCE}
        workspace = None
        clients = None
        active = None
        try:
            workspace = int(_json_command("hyprctl", "-j", "activeworkspace")["id"])
            result["workspace_unchanged"] = workspace == self.workspace
            if not result["workspace_unchanged"]:
                result["errors"].append("Active workspace changed; restoration was not attempted")
                return result
            clients = _json_command("hyprctl", "-j", "clients")
            active = _identity(_json_command("hyprctl", "-j", "activewindow"))
            if owned_pid is not None and any(int(client.get("pid", -1)) == int(owned_pid)
                                             for client in clients):
                result["errors"].append("An owned-process client remains mapped")
                return result
        except Exception as error:
            result["errors"].append("Could not inspect desktop before restoration: " + str(error))
            return result

        try:
            if self.focus is None:
                if active is not None and (owned_pid is None or active["pid"] != int(owned_pid)):
                    result["errors"].append("An unrelated client holds focus; empty focus cannot be restored")
                    return result
                result["focus_restored"] = active is None
            else:
                target = next((client for client in clients
                               if str(client.get("address", "")) == self.focus["address"]
                               and int(client.get("pid", -1)) == self.focus["pid"]
                               and int((client.get("workspace") or {}).get("id", -1)) == self.workspace), None)
                if target is None:
                    result["errors"].append("Original focus target no longer exists on its original workspace")
                    return result
                if active is not None and (active["address"] != self.focus["address"]
                                           or active["pid"] != self.focus["pid"]):
                    if owned_pid is None or active["pid"] != int(owned_pid):
                        result["errors"].append("An unrelated client holds focus; focus was not stolen")
                        return result
                code = (
                    "local a=hl.get_active_window(); local s=hl.get_active_workspace(); "
                    "local found=nil; for _,w in ipairs(hl.get_windows()) do "
                    f'if w.address=={json.dumps(self.focus["address"])} and w.pid=={self.focus["pid"]} '
                    f'and w.workspace and w.workspace.id=={self.workspace} then found=w end end; '
                    f'if s and s.id=={self.workspace} and found and '
                    f'((not a) or a.pid=={int(owned_pid) if owned_pid is not None else -2147483648} '
                    f'or (a.address=={json.dumps(self.focus["address"])} and a.pid=={self.focus["pid"]})) '
                    'then hl.dispatch(hl.dsp.focus({window=found})); return "focused" '
                    'else return "guarded" end'
                )
                guard = command("hyprctl", "repl", "(function() " + code + " end)()")
                if guard.strip() != "focused":
                    result["errors"].append("Atomic focus guard refused restoration")
                    return result
                active = _identity(_json_command("hyprctl", "-j", "activewindow"))
                result["focus_restored"] = bool(active and active["address"] == self.focus["address"]
                                                 and active["pid"] == self.focus["pid"])
                if not result["focus_restored"]:
                    result["errors"].append("Original focus was not observed after dispatch")
                    return result
        except Exception as error:
            result["errors"].append("Could not restore focus: " + str(error))
            return result

        try:
            x, y = round(self.cursor[0]), round(self.cursor[1])
            command("hyprctl", "dispatch", f"hl.dsp.cursor.move({{x={x},y={y}}})")
            observed = _json_command("hyprctl", "-j", "cursorpos")
            result["cursor_restored"] = (abs(float(observed["x"]) - self.cursor[0]) <= CURSOR_TOLERANCE
                                          and abs(float(observed["y"]) - self.cursor[1]) <= CURSOR_TOLERANCE)
            if not result["cursor_restored"]:
                result["errors"].append("Cursor position did not return within tolerance")
            workspace = int(_json_command("hyprctl", "-j", "activeworkspace")["id"])
            result["workspace_unchanged"] = workspace == self.workspace
            active = _identity(_json_command("hyprctl", "-j", "activewindow"))
            result["focus_restored"] = active == self.focus
            if not result["workspace_unchanged"]:
                result["errors"].append("Active workspace changed during restoration")
            if not result["focus_restored"]:
                result["errors"].append("Final focus changed after cursor restoration")
        except Exception as error:
            result["errors"].append("Could not restore cursor: " + str(error))

        if not result["errors"] and result["workspace_unchanged"] and result["focus_restored"] and result["cursor_restored"]:
            result["status"] = "passed"
        return result
