"""Run the rendered noctaliaOverviewEnsure hook against private fixtures only."""

import os
from pathlib import Path
import shlex
import shutil
import socket
import subprocess
import tempfile
import unittest


class OverviewEnsureTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.runtime = self.root / "runtime"
        self.calls = self.root / "systemctl-calls"
        self.bash = shutil.which("bash")
        self.assertIsNotNone(self.bash)
        self.systemd = self.root / "systemd"
        (self.systemd / "bin").mkdir(parents=True)
        self.systemctl = self.systemd / "bin/systemctl"
        self.systemctl.write_text(
            f"#!{self.bash}\nprintf '%s\\n' \"$*\" >> \"$FAKE_CALLS\"\n"
        )
        self.systemctl.chmod(0o755)
        self.environment = dict(os.environ)
        for key in ("XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "BASH_ENV", "ENV"):
            self.environment.pop(key, None)
        self.environment.update(HOME=str(self.root), DRY_RUN_CMD="", FAKE_CALLS=str(self.calls))

    def overview_hook(self):
        source = Path(os.environ["NOCTALIA_OVERVIEW_ENSURE"]).read_text()
        actual = os.environ["ACTIVATION_SYSTEMCTL"]
        self.assertIn(actual, source)
        source = source.replace(actual, shlex.quote(str(self.systemctl)))
        self.assertNotIn(actual, source)
        return source

    def test_overview_hook_defers_without_a_session_bus(self):
        for runtime in ("", str(self.runtime)):
            result = subprocess.run(
                [self.bash, "-eu", "-c", self.overview_hook()],
                env=dict(self.environment, XDG_RUNTIME_DIR=runtime),
                capture_output=True, text=True, timeout=10,
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertFalse(self.calls.exists())

    def test_overview_hook_still_requests_an_idempotent_start_in_session(self):
        self.runtime.mkdir()
        with socket.socket(socket.AF_UNIX) as bus:
            bus.bind(str(self.runtime / "bus"))
            result = subprocess.run(
                [self.bash, "-eu", "-c", self.overview_hook()],
                env=dict(self.environment, XDG_RUNTIME_DIR=str(self.runtime)),
                capture_output=True, text=True, timeout=10,
            )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.calls.read_text().strip(),
                         "--user --no-block start noctalia-overview.service")


if __name__ == "__main__":
    unittest.main()
