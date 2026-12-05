"""Seed isolated product settings only after the product creates its current SQL schema."""

import json
from pathlib import Path
import signal
import sqlite3
import subprocess
import time


def initialize_product_settings(binary, root, env, appearance, theme_id,
                                extra_args=("--disable-desktop-integration",)):
    """Use product startup to initialize DATA/STATE, then seed current DATA settings."""
    root = Path(root)
    endpoint = root / "fixture-init.sock"
    activation = root / "fixture-init-activation.sock"
    startup_env = dict(env)
    startup_env["QT_QPA_PLATFORM"] = "offscreen"
    startup_env["DBUS_SESSION_BUS_ADDRESS"] = "unix:path=" + str(root / "missing-bus")
    runtime = root / "fixture-runtime"
    runtime.mkdir(mode=0o700)
    home = root / "fixture-home"
    home.mkdir(mode=0o700)
    startup_env.update(HOME=str(home), XDG_RUNTIME_DIR=str(runtime),
                       WAYLAND_DISPLAY="missing-wayland", QT_QUICK_BACKEND="software")
    startup_env.pop("HYPRLAND_INSTANCE_SIGNATURE", None)
    args = [str(binary), *extra_args, "--start-hidden",
            "--activation-socket", str(activation), "--debug-socket", str(endpoint)]
    log_path = root / "fixture-init.log"
    with log_path.open("w") as log:
        process = subprocess.Popen(args, cwd=root, env=startup_env, stdout=log, stderr=log,
                                   start_new_session=True)
    deadline = time.monotonic() + 30
    try:
        while not endpoint.exists():
            if process.poll() is not None:
                raise RuntimeError("Private store initialization failed; inspect " + str(log_path))
            if time.monotonic() >= deadline:
                raise RuntimeError("Timed out waiting for the product to initialize its private stores")
            time.sleep(0.05)
    finally:
        if process.poll() is None:
            process.send_signal(signal.SIGTERM)
            try:
                process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()

    data_path = Path(env["XDG_DATA_HOME"]) / "runix" / "db.sqlite"
    settings = {"shortcut_onboarding_dismissed": True}
    connection = sqlite3.connect(data_path, timeout=5)
    try:
        with connection:
            for key, value in settings.items():
                connection.execute(
                    "INSERT INTO settings(key,value) VALUES(?,?) "
                    "ON CONFLICT(key) DO UPDATE SET value=excluded.value",
                    (key, json.dumps(value, separators=(",", ":"))),
                )
            preferences = {
                "mode": appearance,
                "light_id": "ikupenov/sonoma-light.json",
                "dark_id": "ikupenov/sonoma-dark.json",
                "improve_contrast": False,
            }
            preferences[appearance + "_id"] = theme_id
            value = json.dumps(preferences, separators=(",", ":"))
            connection.execute(
                "INSERT INTO appearance_preference(id,value) VALUES(1,?) "
                "ON CONFLICT(id) DO UPDATE SET value=excluded.value", (value,))
    finally:
        connection.close()
