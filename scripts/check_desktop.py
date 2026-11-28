"""Run with python3 scripts/check_desktop.py. Uses fake service/browser commands only."""
from pathlib import Path
import os
import subprocess
import tempfile

launcher = Path(__file__).resolve().parents[1] / "packaging/linux/streampoint-launch"
with tempfile.TemporaryDirectory(prefix="streampoint-launch-check-") as directory:
    root = Path(directory)
    commands = root / "bin"
    commands.mkdir()
    record = root / "calls"
    for name, body in {
        "systemctl": 'printf "systemctl %s\\n" "$*" >>"$CHECK_RECORD"\nexit "${CHECK_SERVICE_EXIT:-0}"',
        "curl": 'printf "ready\\n" >>"$CHECK_RECORD"\nexit "${CHECK_READY_EXIT:-0}"',
        "sleep": "exit 0",
        "xdg-open": 'printf "open %s\\n" "$*" >>"$CHECK_RECORD"',
        "notify-send": 'printf "error\\n" >>"$CHECK_RECORD"',
    }.items():
        path = commands / name
        path.write_text("#!/bin/sh\n" + body + "\n")
        path.chmod(0o755)
    env = {**os.environ, "PATH": str(commands) + ":" + os.environ["PATH"],
           "XDG_RUNTIME_DIR": directory, "CHECK_RECORD": str(record)}
    subprocess.run([str(launcher)], env=env, check=True)
    calls = record.read_text().splitlines()
    assert calls == ["systemctl --user restart streampoint.farmer.service",
                     "systemctl --user is-active --quiet streampoint.farmer.service",
                     "ready", "open http://127.0.0.1:8080"], calls
    record.unlink()
    result = subprocess.run([str(launcher)], env={**env, "CHECK_SERVICE_EXIT": "1"})
    assert result.returncode == 1
    assert record.read_text().splitlines() == [
        "systemctl --user restart streampoint.farmer.service", "error"]
    record.unlink()
    result = subprocess.run([str(launcher)], env={**env, "CHECK_READY_EXIT": "1"})
    assert result.returncode == 1
    calls = record.read_text().splitlines()
    assert calls.count("ready") == 60 and calls[-1] == "error" and not any(line.startswith("open ") for line in calls)
    # A second click while another launcher holds the lock must not restart or open anything.
    import fcntl
    with (root / "streampoint-farmer-launch.lock").open("w") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        record.unlink()
        subprocess.run([str(launcher)], env=env, check=True)
        assert not record.exists()
print("Desktop launcher checks passed: restart, readiness, browser opening, failure, double-click lock.")
