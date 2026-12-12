"""Tooling regressions only: no Qt process, compositor IPC or native input."""

import base64
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, call, patch

from product_verification import FIXTURE_ID, ProductSession, run_scenario, verified_report


def search_snapshot(rows=True):
    return {"search": {"state": {"selected_id": FIXTURE_ID, "count": 3},
                       "visible_rows": ([{"key": FIXTURE_ID, "selected": True},
                                         {"key": "long", "selected": False},
                                         {"key": "support", "selected": False}] if rows else [])}}


class ProductVerificationTests(unittest.TestCase):
    def setUp(self):
        # Bypass native startup, but exercise the real session methods and wait loop.
        self.session = ProductSession.__new__(ProductSession)
        self.session.report = {"checks": []}
        self.session.window = Mock()
        self.session.keyboard = Mock()
        self.session.pointer = Mock()
        self.session.monitors = [{"width": 1920, "height": 1080}]
        self.client = {"address": "0x12"}
        self.session.window._target_window.return_value = ({}, self.client)

    def test_expect_waits_for_observed_outcome(self):
        pending, saved = {"saved": False}, {"saved": True}
        self.session.window.snapshot.side_effect = [pending, saved]
        with patch("native_capture.time.sleep"):
            result = self.session.expect("save", lambda state: state["saved"], "Save completed.")
        self.assertIs(result, saved)
        self.assertEqual(self.session.report["checks"], [
            {"name": "save", "status": "passed", "detail": "Save completed."}])

    def test_failed_repeated_expectation_does_not_keep_old_pass(self):
        self.session.check("save", "Previous save completed.")
        self.session.window.snapshot.return_value = {"saved": False}
        with patch("native_capture.time.monotonic", side_effect=[0, 0, 11]), \
                patch("native_capture.time.sleep"):
            with self.assertRaisesRegex(RuntimeError, "Timed out waiting for Save completed"):
                self.session.expect("save", lambda state: state["saved"], "Save completed.")
        self.assertEqual(self.session.report["checks"], [
            {"name": "save", "status": "incomplete", "detail": "Save completed."}])
        self.assertEqual(self.session.stage, "waiting for Save completed.")

    def test_transport_error_is_not_retried_or_turned_into_success(self):
        self.session.window.snapshot.side_effect = RuntimeError("Connection lost")
        with self.assertRaisesRegex(RuntimeError, "Connection lost"):
            self.session.expect("save", lambda state: True, "Save completed.")
        self.assertEqual(self.session.window.snapshot.call_count, 1)
        self.assertEqual(self.session.report["checks"][0]["status"], "incomplete")

    def test_setup_wait_does_not_publish_an_acceptance_check(self):
        snapshot = {"ready": True}
        self.session.window.snapshot.return_value = snapshot
        self.assertIs(self.session.wait_state(lambda state: state["ready"], "Ready"), snapshot)
        self.assertEqual(self.session.report["checks"], [])

    def test_window_specific_key_stops_on_focus_loss(self):
        self.session.window.focused.side_effect = RuntimeError("Another owned window has input focus")
        with self.assertRaisesRegex(RuntimeError, "input focus"):
            self.session.key("Return", window="settings")
        self.session.window.focused.assert_called_once_with(self.client)
        self.session.keyboard.press.assert_not_called()
        self.session.window.action.assert_not_called()

    def test_window_specific_key_preserves_modifiers(self):
        self.session.key("Return", ctrl=True, shift=True, window="settings")
        self.session.window._target_window.assert_called_once_with(
            self.session.window.snapshot.return_value, "settings")
        self.session.window.focused.assert_called_once_with(self.client)
        self.session.keyboard.press.assert_called_once_with("Return", ctrl=True, alt=False, shift=True)

    def control_snapshot(self):
        return {"controls": [{"id": "save", "enabled": True, "in_view": True, "clipped": False,
                              "window_id": "runix-settings-window",
                              "bounds": {"x": 30, "y": 40, "width": 100, "height": 20}}]}

    def test_click_rejects_unavailable_controls_before_input(self):
        cases = [None, {"enabled": False}, {"in_view": False}, {"clipped": True}, {"destroyed": True}]
        for change in cases:
            with self.subTest(change=change):
                snapshot = self.control_snapshot()
                if change is None:
                    snapshot["controls"] = []
                elif change.get("destroyed"):
                    snapshot["controls"] = [{"id": "save", "destroyed": True}]
                else:
                    snapshot["controls"][0].update(change)
                self.session.window.snapshot.return_value = snapshot
                with self.assertRaisesRegex(RuntimeError, "not enabled and fully visible"):
                    self.session.click("save")
        self.session.pointer.button.assert_not_called()
        self.session.window.point_at.assert_not_called()

    def test_click_resynchronizes_then_targets_control_and_releases(self):
        snapshot = self.control_snapshot()
        self.session.window.snapshot.return_value = snapshot
        self.session.click("save")
        moves = self.session.window.point_at.call_args_list
        self.assertEqual(len(moves), 2)
        for move in moves:
            x, y = move.args[2:4]
            self.assertTrue(30 < x < 130 and 40 < y < 60)
        self.assertNotEqual(moves[0].args[2:4], moves[1].args[2:4])
        self.assertEqual(moves[1].args[2:4], (80, 50))
        self.assertEqual(self.session.pointer.button.call_args_list, [call(True), call(False)])
        self.assertEqual(self.session.window.focused.call_args_list, [call(self.client), call(self.client)])
        self.session.window.action.assert_not_called()

    def test_click_stops_if_focus_changes_during_motion(self):
        self.session.window.snapshot.return_value = self.control_snapshot()
        self.session.window.focused.side_effect = [None, RuntimeError("Focus lost")]
        with self.assertRaisesRegex(RuntimeError, "Focus lost"):
            self.session.click("save")
        self.session.pointer.button.assert_not_called()

    def test_click_releases_even_if_press_fails(self):
        self.session.window.snapshot.return_value = self.control_snapshot()
        self.session.pointer.button.side_effect = [RuntimeError("Input failed"), None]
        with self.assertRaisesRegex(RuntimeError, "Input failed"):
            self.session.click("save")
        self.assertEqual(self.session.pointer.button.call_args_list, [call(True), call(False)])

    def test_scenario_waits_for_delegates_without_requiring_capture(self):
        self.session.search = Mock()
        self.session.capture = Mock()
        self.session.window.snapshot.side_effect = [search_snapshot(rows=False), search_snapshot()]
        with patch("native_capture.time.sleep"):
            run_scenario(self.session, "search", "keyboard")
        self.session.capture.assert_not_called()
        self.assertEqual(self.session.report["checks"][0]["status"], "passed")

    def test_wrong_fixture_cannot_pass_even_when_three_rows_are_visible(self):
        self.session.search = Mock()
        self.session.capture = Mock()
        snapshot = search_snapshot()
        snapshot["search"]["visible_rows"][0]["selected"] = False
        self.session.window.snapshot.return_value = snapshot
        with patch("native_capture.time.monotonic", side_effect=[0, 0, 11]), \
                patch("native_capture.time.sleep"):
            with self.assertRaisesRegex(RuntimeError, "Timed out"):
                run_scenario(self.session, "search", "keyboard")
        self.assertEqual(self.session.report["checks"][0]["status"], "incomplete")
        self.session.capture.assert_not_called()

    def test_capture_is_explicit_and_does_not_skip_activation(self):
        self.session.search = Mock()
        self.session.capture = Mock()
        self.session.activate = Mock()
        self.session.window.snapshot.return_value = search_snapshot()
        run_scenario(self.session, "activate", "pointer", capture=True)
        self.session.capture.assert_called_once_with()
        self.session.activate.assert_called_once_with("pointer")
        self.assertEqual(self.session.report["checks"][0]["status"], "passed")

    def ready_launcher(self, root):
        self.session.output = Path(root)
        self.session.launches = Path(root) / "launches.jsonl"
        snapshot = search_snapshot()
        snapshot["search"]["state"].update(loading=False, activation_enabled=True,
                                            generation=2, applied_generation=2)
        snapshot["window"] = {"visible": True}
        self.session.report["checks"].clear()
        self.session.window.snapshot.side_effect = None
        self.session.window.snapshot.return_value = snapshot
        self.session.window.client.return_value = None
        return snapshot

    def test_activation_dispatches_only_the_selected_native_input(self):
        for mode in ("keyboard", "pointer"):
            with self.subTest(mode=mode), tempfile.TemporaryDirectory() as root:
                snapshot = self.ready_launcher(root)

                def launched(*args, **kwargs):
                    self.session.launches.write_text('["alpha"]\n')
                    # The helper can finish before the launcher hides.
                    hidden = dict(snapshot, window={"visible": False})
                    self.session.window.snapshot.side_effect = [snapshot, hidden]

                self.session.key = Mock(side_effect=launched)
                self.session.click = Mock(side_effect=launched)
                with patch("native_capture.time.sleep"):
                    self.session.activate(mode)
                if mode == "keyboard":
                    self.session.key.assert_called_once_with("Return", window="launcher")
                    self.session.click.assert_not_called()
                else:
                    self.session.click.assert_called_once_with("search-primary-action")
                    self.session.key.assert_not_called()
                retained = json.loads((Path(root) / "after-launch.json").read_text())
                self.assertFalse(retained["window"]["visible"])
                self.assertEqual([(c["name"], c["status"]) for c in self.session.report["checks"]],
                                 [("safe_activation", "passed")])

    def test_activation_rejects_unsafe_selection_before_sending_input(self):
        cases = {"different fixture": {"selected_id": "other"}, "still loading": {"loading": True},
                 "disabled": {"activation_enabled": False}, "stale results": {"applied_generation": 1}}
        for name, change in cases.items():
            with self.subTest(name=name), tempfile.TemporaryDirectory() as root:
                snapshot = self.ready_launcher(root)
                snapshot["search"]["state"].update(change)
                with patch.object(self.session, "key") as key, patch.object(self.session, "click") as click:
                    with self.assertRaisesRegex(RuntimeError, "fixture is not selected and ready"):
                        self.session.activate("keyboard")
                    key.assert_not_called()
                    click.assert_not_called()

    def test_activation_rejects_existing_launch_before_input(self):
        with tempfile.TemporaryDirectory() as root:
            self.ready_launcher(root)
            self.session.launches.write_text('["alpha"]\n')
            with patch.object(self.session, "click") as click, patch.object(self.session, "key") as key:
                with self.assertRaisesRegex(RuntimeError, "before the activation check"):
                    self.session.activate("pointer")
                click.assert_not_called()
                key.assert_not_called()

    def test_activation_rejects_wrong_or_repeated_helper_even_when_hidden(self):
        for name, records in {"wrong": '["other"]\n', "duplicate": '["alpha"]\n' * 2}.items():
            with self.subTest(name=name), tempfile.TemporaryDirectory() as root:
                snapshot = self.ready_launcher(root)

                def launched(*args, **kwargs):
                    self.session.launches.write_text(records)
                    snapshot["window"]["visible"] = False

                with patch.object(self.session, "key", side_effect=launched), patch.object(self.session, "click"):
                    with self.assertRaisesRegex(RuntimeError, "exactly one launch"):
                        self.session.activate("keyboard")
                self.assertEqual(self.session.report["checks"], [])


class ReportVerificationTests(unittest.TestCase):
    def report(self):
        return {"status": "passed", "checks": [{"name": "outcome", "status": "passed"}],
                "cleanup": {"status": "passed", "child_reaped": True, "disposable_state_removed": True},
                "desktop_handoff": {"status": "passed"}, "captures": []}

    def test_incomplete_evidence_cannot_be_consumed_as_a_pass(self):
        cleanup = self.report()["cleanup"]
        cases = {
            "overall failure": {"status": "failed"},
            "no observations": {"checks": []},
            "partially complete": {"checks": [{"name": "first", "status": "passed"},
                                              {"name": "second", "status": "incomplete"}]},
            "cleanup failed": {"cleanup": dict(cleanup, status="failed")},
            "child still running": {"cleanup": dict(cleanup, child_reaped=False)},
            "private state remains": {"cleanup": dict(cleanup, disposable_state_removed=False)},
            "handoff failed": {"desktop_handoff": {"status": "failed"}},
        }
        for name, change in cases.items():
            with self.subTest(name=name), tempfile.TemporaryDirectory() as root:
                report = dict(self.report(), **change)
                (Path(root) / "report.json").write_text(json.dumps(report))
                with self.assertRaises(RuntimeError):
                    verified_report(root)

    def test_report_requires_the_recorded_capture_to_exist_and_match(self):
        with tempfile.TemporaryDirectory() as root:
            output = Path(root)
            report = self.report()
            report["captures"] = [{"image": "search.png", "pixel_size": [1, 1]}]
            (output / "report.json").write_text(json.dumps(report))
            with self.assertRaises(FileNotFoundError):
                verified_report(root)
            image = output / "search.png"
            image.write_bytes(b"not a PNG")
            with self.assertRaises(RuntimeError):
                verified_report(root)
            image.write_bytes(base64.b64decode(
                "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+a9S8AAAAASUVORK5CYII="))
            self.assertEqual(verified_report(root), report)
            report["captures"][0]["pixel_size"] = [2, 1]
            (output / "report.json").write_text(json.dumps(report))
            with self.assertRaises(RuntimeError):
                verified_report(root)

    def test_failed_handoff_invalidates_the_session_report(self):
        with tempfile.TemporaryDirectory() as root:
            session = ProductSession(__file__, Path(root) / "artifacts")

            def started():
                session.desktop = Mock()
                session.desktop.restore.return_value = {"status": "failed", "errors": ["Focus not restored"]}
                session.check("startup", "Controlled startup completed.")

            with patch.object(session, "_start", side_effect=started):
                with self.assertRaises(RuntimeError):
                    with session:
                        pass
            report = json.loads((session.output / "report.json").read_text())
            self.assertEqual(report["status"], "failed")
            self.assertEqual(report["cleanup"]["status"], "failed")
            self.assertIn("Focus not restored", report["cleanup"]["errors"])

    def test_scenario_error_still_restores_desktop_and_retains_failure(self):
        with tempfile.TemporaryDirectory() as root:
            session = ProductSession(__file__, Path(root) / "artifacts")

            def started():
                session.desktop = Mock()
                session.desktop.restore.return_value = {"status": "passed", "errors": []}
                session.check("startup", "Controlled startup completed.")

            with patch.object(session, "_start", side_effect=started):
                with self.assertRaisesRegex(ValueError, "Scenario failed"):
                    with session:
                        raise ValueError("Scenario failed")
            report = json.loads((session.output / "report.json").read_text())
            self.assertEqual(report["status"], "failed")
            self.assertEqual(report["failure"]["message"], "Scenario failed")
            self.assertEqual(report["desktop_handoff"]["status"], "passed")
            session.desktop.restore.assert_called_once_with(None)


if __name__ == "__main__":
    unittest.main()
