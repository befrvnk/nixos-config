"""Native control wiring and mocked brightness/DDC tests. No live hardware calls."""

import fcntl
import json
import os
from pathlib import Path
import select
import shutil
import subprocess
import tempfile
import unittest


class OsdControlTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.calls = self.root / "calls"
        self.runtime = self.root / "runtime"
        self.runtime.mkdir(mode=0o700)
        tools = self.root / "bin"
        tools.mkdir()
        header = f"#!{shutil.which('bash')}\nset -euo pipefail\n"
        scripts = {
            "brightnessctl": '''printf 'brightnessctl %s\\n' "$*" >> "$TEST_CALLS"
if [ "$1" = -q ]; then exit "${MOCK_BRIGHTNESS_FAILURE:-0}"; fi
if [ "$1" = -m ]; then
  if [[ -n "${MOCK_READ_FAILURE:-}" ]]; then exit "$MOCK_READ_FAILURE"; fi
  printf 'amdgpu_bl1,backlight,100,%s%%,255\\n' "$MOCK_BRIGHTNESS"
fi
''',
            "noctalia": '''printf 'noctalia %s\\n' "$*" >> "$TEST_CALLS"
if [[ -n "${TEST_PAUSE_OSD:-}" ]]; then
  echo ready
  read -r || true
fi
exit "${MOCK_OSD_FAILURE:-0}"
''',
            "ddcutil": '''printf 'ddcutil %s\\n' "$*" >> "$TEST_CALLS"
if ! mkdir "$TEST_DDC_ACTIVE" 2>/dev/null; then printf 'ddcutil overlap\\n' >> "$TEST_CALLS"; fi
if [ -n "${MOCK_DDC_RETARGET:-}" ] && [ ! -e "$TEST_RETARGETED" ]; then
  printf '%s\\n' "$MOCK_DDC_RETARGET" > "$XDG_RUNTIME_DIR/brightness-ctl/target"
  touch "$TEST_RETARGETED"
fi
sleep "${MOCK_DDC_DELAY:-0}"
rmdir "$TEST_DDC_ACTIVE" 2>/dev/null || true
''',
        }
        for name, body in scripts.items():
            path = tools / name
            path.write_text(header + body)
            path.chmod(0o755)
        flock_bin = Path(os.environ["ACTIVATION_UTIL_LINUX"]) / "bin"
        self.environment = dict(os.environ, PATH=f"{tools}:{flock_bin}:{os.environ['PATH']}",
                                HOME=str(self.root), XDG_RUNTIME_DIR=str(self.runtime),
                                TEST_CALLS=str(self.calls), TEST_RETARGETED=str(self.root / "retargeted"),
                                TEST_DDC_ACTIVE=str(self.root / "ddc-active"), MOCK_BRIGHTNESS="42")
        self.integration = json.loads(Path(os.environ["OSD_INTEGRATION"]).read_text())

    def brightness(self, action):
        return subprocess.run([shutil.which("bash"), os.environ["BRIGHTNESS_CONTROL_SCRIPT"], *action],
                              env=self.environment, capture_output=True, text=True, timeout=10)

    def pause_at_osd(self, level):
        process = subprocess.Popen([shutil.which("bash"), os.environ["BRIGHTNESS_CONTROL_SCRIPT"], "raise"],
                                   env=dict(self.environment, MOCK_BRIGHTNESS=str(level), TEST_PAUSE_OSD="1"),
                                   stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        self.addCleanup(self.finish_press, process)
        self.assertTrue(select.select([process.stdout], [], [], 10)[0], "OSD not reached")
        self.assertEqual(process.stdout.readline(), "ready\n")
        return process

    def finish_press(self, process):
        if process.returncode is None:
            _, stderr = process.communicate(timeout=10)
            self.assertEqual(process.returncode, 0, stderr)

    def assert_ddc_lock_released(self):
        with (self.runtime / "brightness-ctl/ddc.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)

    def commands(self):
        return self.calls.read_text().splitlines() if self.calls.exists() else []

    def test_native_volume_bindings_steps_and_caps_are_declared_without_running_them(self):
        bindings = self.integration["binds"]
        for key, command in (("XF86AudioRaiseVolume", "volume-up"),
                             ("XF86AudioLowerVolume", "volume-down")):
            action = bindings[key]["action"]
            self.assertIn("/bin/noctalia msg " + command, action)
            self.assertTrue(action.endswith(" 5%"))
        action = bindings["XF86AudioMute"]["action"]
        self.assertIn("/bin/noctalia msg volume-mute", action)
        self.assertFalse(self.integration["audio"]["enable_overdrive"])
        self.assertEqual(self.integration["osd"]["position"], "top_center")
        self.assertEqual(self.integration["osd"]["position_vertical"], "top_center")
        self.assertEqual(self.integration["osd"]["offset_y"], 50)
        kinds = self.integration["osd"]["kinds"]
        self.assertTrue(kinds["volume"] and kinds["volume_output"] and kinds["brightness"])
        self.assertFalse(kinds["volume_input"])
        self.assertFalse(kinds["lock_keys"])
        for key, action in (("XF86MonBrightnessUp", "raise"), ("XF86MonBrightnessDown", "lower")):
            self.assertEqual(bindings[key]["action"], f"spawn brightness-ctl {action}")
        self.assertFalse(self.calls.exists())

    def test_framework_audio_initialization_is_preserved_and_cache_init_removed(self):
        commands = self.integration["startup"]
        self.assertEqual(len(commands), 1)
        script = Path(commands[0]).read_text()
        self.assertIn("pw-loopback", script)
        self.assertIn("timeout 0.5", script)
        self.assertIn("media.class=Audio/Sink", script)
        self.assertIn("node.target=@DEFAULT_AUDIO_SINK@", script)
        self.assertNotIn("volume-ctl", script)
        self.assertNotIn("xwayland-satellite", script)

    def test_brightness_still_changes_internal_and_syncs_ddc_with_display_only_osd(self):
        for action, step in (("raise", "5%+"), ("lower", "5%-")):
            self.calls.unlink(missing_ok=True)
            result = self.brightness([action])
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(self.commands(), [f"brightnessctl -q set {step}", "brightnessctl -m",
                                               "noctalia msg brightness-osd 42%", "ddcutil setvcp 10 42"])
        self.assertEqual((self.runtime / "brightness-ctl/target").read_text(), "42\n")
        self.assert_ddc_lock_released()

    def test_missing_native_osd_does_not_block_hardware_sync(self):
        self.environment["MOCK_OSD_FAILURE"] = "1"
        result = self.brightness(["raise"])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("ddcutil setvcp 10 42", self.commands())

    def test_failed_internal_change_does_not_show_or_sync_stale_brightness(self):
        self.environment["MOCK_BRIGHTNESS_FAILURE"] = "2"
        result = self.brightness(["raise"])
        self.assertEqual(result.returncode, 2)
        self.assertEqual(self.commands(), ["brightnessctl -q set 5%+"])
        self.assertFalse((self.runtime / "brightness-ctl/target").exists())

    def test_failed_read_does_not_publish_an_empty_target(self):
        self.environment["MOCK_READ_FAILURE"] = "3"
        result = self.brightness(["raise"])
        self.assertEqual(result.returncode, 3)
        self.assertEqual(self.commands(), ["brightnessctl -q set 5%+", "brightnessctl -m"])
        self.assertFalse((self.runtime / "brightness-ctl/target").exists())

    def test_external_worker_catches_up_when_target_changes(self):
        self.environment["MOCK_DDC_RETARGET"] = "75"
        result = self.brightness(["raise"])
        self.assertEqual(result.returncode, 0, result.stderr)
        ddc = [line for line in self.commands() if line.startswith("ddcutil")]
        self.assertEqual(ddc, ["ddcutil setvcp 10 42", "ddcutil setvcp 10 75"])
        self.assert_ddc_lock_released()

    def test_delayed_osd_cannot_overwrite_a_newer_internal_brightness(self):
        first = self.pause_at_osd(42)
        self.environment["MOCK_BRIGHTNESS"] = "47"
        result = self.brightness(["raise"])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("ddcutil setvcp 10 47", self.commands())
        self.finish_press(first)
        self.assertEqual((self.runtime / "brightness-ctl/target").read_text(), "47\n")
        self.assertEqual(self.commands()[-1], "ddcutil setvcp 10 47")

    def test_reacquiring_worker_reapplies_same_target_after_another_worker(self):
        # Force another worker to apply 75 in the unlock gap, then publish 42
        # again just as the original worker reacquires the real lock.
        flock = self.root / "bin/flock"
        flock.write_text(f"#!{shutil.which('bash')}\n" + '''set -euo pipefail
real_flock="$ACTIVATION_UTIL_LINUX/bin/flock"
state="$XDG_RUNTIME_DIR/brightness-ctl"
"$real_flock" "$@"
if [[ $1 == -u && ! -e "$TEST_RETARGETED" ]]; then
  touch "$TEST_RETARGETED"
  echo 75 > "$state/target"
  "$real_flock" -n "$state/ddc.lock" ddcutil setvcp 10 75
elif [[ $1 == -n && -e "$TEST_RETARGETED" ]]; then
  echo 42 > "$state/target"
fi
''')
        flock.chmod(0o755)
        result = self.brightness(["raise"])
        self.assertEqual(result.returncode, 0, result.stderr)
        ddc = [line for line in self.commands() if line.startswith("ddcutil")]
        self.assertEqual(ddc, ["ddcutil setvcp 10 42", "ddcutil setvcp 10 75", "ddcutil setvcp 10 42"])
        self.assert_ddc_lock_released()

    def test_held_worker_lock_avoids_second_ddc_worker(self):
        state = self.runtime / "brightness-ctl"
        state.mkdir()
        with (state / "ddc.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            result = self.brightness(["lower"])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("noctalia msg brightness-osd 42%", self.commands())
        self.assertFalse(any(line.startswith("ddcutil") for line in self.commands()))

    def test_stale_lock_file_from_killed_worker_does_not_block_sync(self):
        state = self.runtime / "brightness-ctl"
        state.mkdir()
        (state / "ddc.lock").touch()
        result = self.brightness(["lower"])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("ddcutil setvcp 10 42", self.commands())
        self.assert_ddc_lock_released()

    def test_concurrent_presses_serialize_ddc_and_finish_at_latest_target(self):
        self.environment["MOCK_DDC_DELAY"] = "0.05"
        presses = [self.pause_at_osd(level) for level in range(10, 90, 10)]
        for press in presses:
            press.stdin.write("\n")
            press.stdin.flush()
        for press in presses:
            self.finish_press(press)
        ddc = [line for line in self.commands() if line.startswith("ddcutil")]
        self.assertNotIn("ddcutil overlap", ddc)
        self.assertEqual(ddc[-1], "ddcutil setvcp 10 80")
        self.assert_ddc_lock_released()

    def test_invalid_actions_do_not_touch_hardware(self):
        for args in ([], ["invalid"]):
            result = self.brightness(args)
            self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.commands(), [])


if __name__ == "__main__":
    unittest.main()
