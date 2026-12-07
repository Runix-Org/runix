"""Deterministic desktop handoff contract tests; no compositor IPC is performed."""

import json
import re
import unittest
from unittest.mock import patch

import desktop_verification as desktop


class DesktopVerificationTests(unittest.TestCase):
    def setUp(self):
        self.state = desktop.DesktopState(
            {"address": "0xabc", "pid": 10, "workspace": 2}, 2, (12.4, 33.6))
        self.clients = [{"address": "0xabc", "pid": 10, "workspace": {"id": 2}}]
        self.active = {"address": "0xdef", "pid": 90, "workspace": {"id": 2}}
        self.cursor = {"x": 1, "y": 1}
        self.calls = []
        def transport(*args):
            self.calls.append(args)
            if args[:3] == ("hyprctl", "-j", "activeworkspace"):
                return '{"id":2}'
            if args[:3] == ("hyprctl", "-j", "clients"):
                return json.dumps(self.clients)
            if args[:3] == ("hyprctl", "-j", "activewindow"):
                return json.dumps(self.active)
            if args[:3] == ("hyprctl", "-j", "cursorpos"):
                return json.dumps(self.cursor)
            if args[:2] == ("hyprctl", "repl"):
                self.active = {"address": "0xabc", "pid": 10, "workspace": {"id": 2}}
                return "focused"
            if args[:2] == ("hyprctl", "dispatch"):
                x, y = re.search(r"x=(-?\d+),y=(-?\d+)", args[2]).groups()
                self.cursor = {"x": int(x), "y": int(y)}
                return "ok"
            raise AssertionError(args)
        self.transport = transport

    def run_restore(self, owned_pid=90):
        with patch.object(desktop, "command", side_effect=self.transport):
            return self.state.restore(owned_pid)

    def test_focus_precedes_cursor_and_fractional_position_is_tolerated(self):
        report = self.run_restore()
        self.assertEqual(report["status"], "passed")
        focus = next(i for i, call in enumerate(self.calls) if call[:2] == ("hyprctl", "repl"))
        cursor = next(i for i, call in enumerate(self.calls) if call[:2] == ("hyprctl", "dispatch"))
        self.assertLess(focus, cursor)
        self.assertEqual(report["cursor_tolerance"], 1.0)

    def test_workspace_change_does_not_mutate_focus_or_cursor(self):
        def changed_workspace(*args):
            self.calls.append(args)
            return '{"id":8}'
        with patch.object(desktop, "command", side_effect=changed_workspace):
            report = self.state.restore()
        self.assertEqual(report["status"], "failed")
        self.assertFalse(any(call[:2] in (("hyprctl", "repl"), ("hyprctl", "dispatch"))
                             for call in self.calls))

    def test_unrelated_focus_is_not_stolen(self):
        self.active = {"address": "0x999", "pid": 91, "workspace": {"id": 2}}
        report = self.run_restore()
        self.assertEqual(report["status"], "failed")
        self.assertFalse(any(call[:2] == ("hyprctl", "repl") for call in self.calls))

    def test_vanished_or_reused_target_is_never_focused(self):
        candidates = {"vanished": [], "address reused": [dict(self.clients[0], pid=11)],
                      "moved workspace": [dict(self.clients[0], workspace={"id": 8})]}
        for name, clients in candidates.items():
            with self.subTest(name=name):
                self.calls.clear()
                self.clients = clients
                report = self.run_restore()
                self.assertEqual(report["status"], "failed")
                self.assertFalse(any(call[:2] in (("hyprctl", "repl"), ("hyprctl", "dispatch"))
                                     for call in self.calls))

    def test_remaining_owned_client_blocks_restoration(self):
        self.clients.append({"address": "0xaaa", "pid": 90, "workspace": {"id": 2}})
        report = self.run_restore()
        self.assertEqual(report["status"], "failed")
        self.assertFalse(any(call[:2] == ("hyprctl", "repl") for call in self.calls))

    def test_focus_transport_failure_returns_failed_report(self):
        def fail(*args):
            if args[:2] == ("hyprctl", "repl"):
                raise RuntimeError("IPC unavailable")
            return self.transport(*args)
        with patch.object(desktop, "command", side_effect=fail):
            report = self.state.restore(90)
        self.assertEqual(report["status"], "failed")
        self.assertTrue(report["errors"])

    def test_final_cursor_mismatch_is_reported(self):
        # A miss on either axis alone must fail. Model the observed position,
        # not how many IPC queries the restore operation uses to reach it.
        for x, y in ((14, 34), (12, 32)):
            with self.subTest(observed=(x, y)):
                def mismatch(*args):
                    if args[:3] == ("hyprctl", "-j", "cursorpos"):
                        return json.dumps({"x": x, "y": y})
                    return self.transport(*args)
                with patch.object(desktop, "command", side_effect=mismatch):
                    report = self.state.restore(90)
                self.assertEqual(report["status"], "failed")
                self.assertFalse(report["cursor_restored"])

    def test_cursor_motion_cannot_hide_final_focus_loss(self):
        def focus_changes(*args):
            result = self.transport(*args)
            if args[:2] == ("hyprctl", "dispatch"):
                self.active = {"address": "0x777", "pid": 77, "workspace": {"id": 2}}
            return result
        with patch.object(desktop, "command", side_effect=focus_changes):
            report = self.state.restore(90)
        self.assertEqual(report["status"], "failed")
        self.assertFalse(report["focus_restored"])

    def test_empty_original_focus_does_not_claim_an_unrelated_client(self):
        self.state.focus = None
        self.active = {"address": "0x777", "pid": 77, "workspace": {"id": 2}}
        report = self.run_restore()
        self.assertEqual(report["status"], "failed")
        self.assertFalse(report["focus_restored"])
        self.assertFalse(any(call[:2] in (("hyprctl", "repl"), ("hyprctl", "dispatch"))
                             for call in self.calls))


if __name__ == "__main__":
    unittest.main()
