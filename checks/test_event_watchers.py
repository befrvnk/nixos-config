"""Exercise the event-driven lid, AC power-profile, and audio-inhibit watchers with mocked system tools."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


REPO_ROOT = Path(__file__).resolve().parent.parent


class LidMonitorTests(unittest.TestCase):
    SCRIPT = Path(os.environ.get("LID_MONITOR_SCRIPT", REPO_ROOT / "modules/hardware/fprintd/lid-monitor.sh"))

    def run_watcher(self, *, initial_proc="open", events=(), busctl_prop="b false", use_proc=True):
        bash = shutil.which("bash")
        self.assertIsNotNone(bash)
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            tools = tmp_path / "bin"
            tools.mkdir()
            for name in ("touch", "rm"):
                real = shutil.which(name)
                self.assertIsNotNone(real)
                (tools / name).symlink_to(real)

            proc_dir = tmp_path / "lid"
            lid_file = proc_dir / "LID0" / "state"
            if use_proc:
                lid_file.parent.mkdir(parents=True)
                lid_file.write_text(f"state:      {initial_proc}\n")

            flag_file = tmp_path / "fprintd-lid-closed"
            calls_file = tmp_path / "calls.jsonl"
            events_file = tmp_path / "events.json"
            events_file.write_text(json.dumps(list(events)))

            gdbus = tools / "gdbus"
            gdbus.write_text(
                f"""#!{sys.executable}
import json, os, pathlib, sys, time
with open(os.environ["CALLS"], "a") as f:
    f.write(json.dumps(["gdbus", *sys.argv[1:]]) + "\\n")
lid_file = pathlib.Path(os.environ["LID_FILE"])
bus_state = pathlib.Path(os.environ["BUS_STATE"])
for ev in json.loads(pathlib.Path(os.environ["EVENTS_FILE"]).read_text()):
    if "proc" in ev and lid_file.parent.exists():
        lid_file.write_text(f"state:      {{ev['proc']}}\\n")
    if "bus" in ev:
        bus_state.write_text(ev["bus"])
    print(ev["line"], flush=True)
    time.sleep(ev.get("sleep", 0.05))
"""
            )
            gdbus.chmod(0o755)

            bus_state = tmp_path / "bus_state"
            bus_state.write_text(busctl_prop)
            busctl = tools / "busctl"
            busctl.write_text(
                f"""#!{sys.executable}
import json, os, pathlib, sys
with open(os.environ["CALLS"], "a") as f:
    f.write(json.dumps(["busctl", *sys.argv[1:]]) + "\\n")
print(pathlib.Path(os.environ["BUS_STATE"]).read_text().strip())
"""
            )
            busctl.chmod(0o755)

            systemctl = tools / "systemctl"
            systemctl.write_text(
                f"""#!{sys.executable}
import json, os, sys
with open(os.environ["CALLS"], "a") as f:
    f.write(json.dumps(["systemctl", *sys.argv[1:]]) + "\\n")
"""
            )
            systemctl.chmod(0o755)

            env = {
                "PATH": str(tools),
                "LID_CLOSED_FLAG": str(flag_file),
                "LID_PROC_DIR": str(proc_dir),
                "LID_FILE": str(lid_file),
                "BUS_STATE": str(bus_state),
                "CALLS": str(calls_file),
                "EVENTS_FILE": str(events_file),
            }
            result = subprocess.run(
                [bash, str(self.SCRIPT)],
                env=env,
                capture_output=True,
                text=True,
                timeout=10,
            )
            calls = [json.loads(line) for line in calls_file.read_text().splitlines()] if calls_file.exists() else []
            return result, calls, flag_file.exists()

    def test_open_to_closed_to_open_transitions(self):
        events = [
            {"proc": "closed", "line": "/org/freedesktop/UPower: PropertiesChanged ({'OnBattery': <true>})"},
            {"proc": "closed", "line": "/org/freedesktop/UPower: PropertiesChanged ({'LidIsClosed': <true>})"},
            {"proc": "closed", "line": "/org/freedesktop/UPower: PropertiesChanged ({'LidIsClosed': <true>})"},
            {"proc": "open", "line": "/org/freedesktop/UPower: PropertiesChanged ({'LidIsClosed': <false>})"},
        ]
        result, calls, flag_exists = self.run_watcher(initial_proc="open", events=events)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(flag_exists)
        stops = [c for c in calls if c[0] == "systemctl"]
        self.assertEqual(stops, [["systemctl", "stop", "fprintd.service"]])

    def test_initial_closed_creates_flag_and_stops_fprintd(self):
        result, calls, flag_exists = self.run_watcher(initial_proc="closed", events=[])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(flag_exists)
        stops = [c for c in calls if c[0] == "systemctl"]
        self.assertEqual(stops, [["systemctl", "stop", "fprintd.service"]])

    def test_falls_back_to_upower_busctl_when_procfs_absent(self):
        events = [
            {"bus": "b true", "line": "/org/freedesktop/UPower: PropertiesChanged ({'LidIsClosed': <true>})"},
        ]
        result, calls, flag_exists = self.run_watcher(use_proc=False, busctl_prop="b false", events=events)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(flag_exists)
        self.assertTrue(any(c[0] == "busctl" for c in calls))
        self.assertEqual([c for c in calls if c[0] == "systemctl"], [["systemctl", "stop", "fprintd.service"]])


class PowerProfileAutoSwitchTests(unittest.TestCase):
    SCRIPT = Path(
        os.environ.get(
            "POWER_PROFILE_AUTO_SWITCH_SCRIPT",
            REPO_ROOT / "modules/hardware/power-profile-auto-switch.sh",
        )
    )

    def run_watcher(self, *, initial_online="0", events=(), fail_first_busctl=0):
        bash = shutil.which("bash")
        self.assertIsNotNone(bash)
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            tools = tmp_path / "bin"
            tools.mkdir()

            supply_dir = tmp_path / "power_supply"
            ac_dir = supply_dir / "ACAD"
            ac_dir.mkdir(parents=True)
            (ac_dir / "type").write_text("Mains\n")
            online_file = ac_dir / "online"
            online_file.write_text(f"{initial_online}\n")

            calls_file = tmp_path / "calls.jsonl"
            events_file = tmp_path / "events.json"
            events_file.write_text(json.dumps(list(events)))
            fail_count_file = tmp_path / "fail_count"
            fail_count_file.write_text(str(fail_first_busctl))

            # Fast no-op sleep so retry tests stay instant.
            sleep_bin = tools / "sleep"
            sleep_bin.write_text("#!/bin/sh\nexit 0\n")
            sleep_bin.chmod(0o755)

            udevadm = tools / "udevadm"
            udevadm.write_text(
                f"""#!{sys.executable}
import json, os, pathlib, sys, time
with open(os.environ["CALLS"], "a") as f:
    f.write(json.dumps(["udevadm", *sys.argv[1:]]) + "\\n")
online = pathlib.Path(os.environ["ONLINE_FILE"])
print("monitor will print the received events for:", flush=True)
print("UDEV - the event which udev sends out after rule processing", flush=True)
print("", flush=True)
for ev in json.loads(pathlib.Path(os.environ["EVENTS_FILE"]).read_text()):
    if "online" in ev:
        online.write_text(f"{{ev['online']}}\\n")
    print(ev["line"], flush=True)
    time.sleep(ev.get("sleep", 0.05))
"""
            )
            udevadm.chmod(0o755)

            busctl = tools / "busctl"
            busctl.write_text(
                f"""#!{sys.executable}
import json, os, pathlib, sys
with open(os.environ["CALLS"], "a") as f:
    f.write(json.dumps(["busctl", *sys.argv[1:]]) + "\\n")
fc = pathlib.Path(os.environ["FAIL_COUNT"])
remaining = int(fc.read_text().strip())
if remaining > 0:
    fc.write_text(str(remaining - 1))
    sys.exit(1)
"""
            )
            busctl.chmod(0o755)

            env = {
                "PATH": str(tools),
                "POWER_SUPPLY_DIR": str(supply_dir),
                "ONLINE_FILE": str(online_file),
                "CALLS": str(calls_file),
                "EVENTS_FILE": str(events_file),
                "FAIL_COUNT": str(fail_count_file),
            }
            result = subprocess.run(
                [bash, str(self.SCRIPT)],
                env=env,
                capture_output=True,
                text=True,
                timeout=10,
            )
            calls = [json.loads(line) for line in calls_file.read_text().splitlines()] if calls_file.exists() else []
            return result, calls

    def test_switches_only_on_ac_transitions(self):
        events = [
            # Battery percentage tick while still unplugged: must not call busctl.
            {"online": "0", "line": "UDEV  [1.0] change   /devices/BAT1/power_supply/BAT1 (power_supply)"},
            # Plug in AC: must switch to performance.
            {"online": "1", "line": "UDEV  [2.0] change   /devices/ACAD/power_supply/ACAD (power_supply)"},
            # Duplicate UDEV event while plugged in: must not call busctl again.
            {"online": "1", "line": "UDEV  [3.0] change   /devices/BAT1/power_supply/BAT1 (power_supply)"},
            # Unplug AC: must switch to balanced.
            {"online": "0", "line": "UDEV  [4.0] change   /devices/ACAD/power_supply/ACAD (power_supply)"},
        ]
        result, calls = self.run_watcher(initial_online="0", events=events)
        self.assertEqual(result.returncode, 0, result.stderr)
        profiles = [c[-1] for c in calls if c[0] == "busctl"]
        self.assertEqual(profiles, ["performance", "balanced"])

    def test_retries_transient_busctl_failure(self):
        events = [
            {"online": "1", "line": "UDEV  [2.0] change   /devices/ACAD/power_supply/ACAD (power_supply)"},
        ]
        result, calls = self.run_watcher(initial_online="0", events=events, fail_first_busctl=1)
        self.assertEqual(result.returncode, 0, result.stderr)
        profiles = [c[-1] for c in calls if c[0] == "busctl"]
        self.assertEqual(profiles, ["performance", "performance"])


class AudioIdleInhibitTests(unittest.TestCase):
    SCRIPT = Path(
        os.environ.get(
            "AUDIO_IDLE_INHIBIT_SCRIPT",
            REPO_ROOT / "home-manager/nixos/audio-idle-inhibit/audio-idle-inhibit.sh",
        )
    )

    def run_watcher(self, *, initial_status="", steps=()):
        bash = shutil.which("bash")
        self.assertIsNotNone(bash)
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            tools = tmp_path / "bin"
            tools.mkdir()

            status_file = tmp_path / "wpctl_status.txt"
            status_file.write_text(initial_status)
            calls_file = tmp_path / "calls.jsonl"
            steps_file = tmp_path / "steps.json"
            steps_file.write_text(json.dumps(list(steps)))

            # Pass-through stdbuf so Python stubs run cleanly without LD_PRELOAD noise.
            stdbuf = tools / "stdbuf"
            stdbuf.write_text('#!/bin/sh\nshift\nexec "$@"\n')
            stdbuf.chmod(0o755)

            wpctl = tools / "wpctl"
            wpctl.write_text(
                f"""#!{sys.executable}
import json, os, pathlib, sys
with open(os.environ["CALLS"], "a") as f:
    f.write(json.dumps(["wpctl", *sys.argv[1:]]) + "\\n")
print(pathlib.Path(os.environ["STATUS_FILE"]).read_text(), end="")
"""
            )
            wpctl.chmod(0o755)

            inhibit = tools / "systemd-inhibit"
            inhibit.write_text(
                f"""#!{sys.executable}
import json, os, signal, sys, time
with open(os.environ["CALLS"], "a") as f:
    f.write(json.dumps(["inhibit-start", *sys.argv[1:]]) + "\\n")
def on_term(signum, frame):
    with open(os.environ["CALLS"], "a") as f:
        f.write(json.dumps(["inhibit-stop"]) + "\\n")
    sys.exit(0)
signal.signal(signal.SIGTERM, on_term)
while True:
    time.sleep(0.05)
"""
            )
            inhibit.chmod(0o755)

            pw_mon = tools / "pw-mon"
            pw_mon.write_text(
                f"""#!{sys.executable}
import json, os, pathlib, time
status_file = pathlib.Path(os.environ["STATUS_FILE"])
for step in json.loads(pathlib.Path(os.environ["STEPS_FILE"]).read_text()):
    if "status" in step:
        status_file.write_text(step["status"])
    for line in step["lines"]:
        print(line, flush=True)
    time.sleep(step.get("sleep", 0.08))
"""
            )
            pw_mon.chmod(0o755)

            env = {
                "PATH": str(tools),
                "STATUS_FILE": str(status_file),
                "CALLS": str(calls_file),
                "STEPS_FILE": str(steps_file),
            }
            result = subprocess.run(
                [bash, str(self.SCRIPT)],
                env=env,
                capture_output=True,
                text=True,
                timeout=15,
            )
            calls = [json.loads(line) for line in calls_file.read_text().splitlines()] if calls_file.exists() else []
            return result, calls

    def test_acquires_releases_and_ignores_client_events(self):
        steps = [
            # 1. Active link added -> acquire inhibitor.
            {
                "status": "Streams:\n 88. Firefox [active]\n",
                "lines": [
                    "added:",
                    "\tid: 88",
                    "\tpermissions: rwxm-",
                    "\ttype: PipeWire:Interface:Link (version 3)",
                    "",
                ],
            },
            # 2. Transient Client add/remove (like wpctl itself) -> must NOT trigger wpctl or re-inhibit.
            {
                "lines": [
                    "added:",
                    "\tid: 200",
                    "\tpermissions: rwxm-",
                    "\ttype: PipeWire:Interface:Client (version 3)",
                    "",
                    "removed:",
                    "\tid: 200",
                    "",
                ],
            },
            # 3. Link pauses -> release inhibitor.
            {
                "status": "Streams:\n 88. Firefox [paused]\n",
                "lines": [
                    "changed:",
                    "\tid: 88",
                    "\ttype: PipeWire:Interface:Link (version 3)",
                    "",
                ],
            },
            # 4. Link resumes -> re-acquire inhibitor.
            {
                "status": "Streams:\n 88. Firefox [active]\n",
                "lines": [
                    "changed:",
                    "\tid: 88",
                    "\ttype: PipeWire:Interface:Link (version 3)",
                    "",
                ],
            },
            # 5. Tracked link removed -> release inhibitor.
            {
                "status": "Streams:\n",
                "lines": [
                    "removed:",
                    "\tid: 88",
                    "",
                ],
            },
        ]
        result, calls = self.run_watcher(initial_status="Streams:\n", steps=steps)
        self.assertEqual(result.returncode, 0, result.stderr)
        inhibit_events = [c[0] for c in calls if c[0].startswith("inhibit-")]
        self.assertEqual(inhibit_events, ["inhibit-start", "inhibit-stop", "inhibit-start", "inhibit-stop"])
        # 1 startup sync + 4 node/link transitions (step 2 client events must add 0 wpctl calls).
        wpctl_calls = [c for c in calls if c[0] == "wpctl"]
        self.assertEqual(len(wpctl_calls), 5, calls)

    def test_releases_inhibitor_on_pw_mon_eof(self):
        steps = [
            {
                "status": "Streams:\n 99. mpv [active]\n",
                "lines": [
                    "added:",
                    "\tid: 99",
                    "\ttype: PipeWire:Interface:Node (version 3)",
                    "",
                ],
                "sleep": 0.4,
            },
        ]
        result, calls = self.run_watcher(initial_status="Streams:\n", steps=steps)
        self.assertEqual(result.returncode, 0, result.stderr)
        inhibit_events = [c[0] for c in calls if c[0].startswith("inhibit-")]
        self.assertEqual(inhibit_events, ["inhibit-start", "inhibit-stop"])


class UmbrielPowerModeTests(unittest.TestCase):
    SCRIPT = Path(
        os.environ.get(
            "UMBRIEL_POWER_MODE_SCRIPT",
            REPO_ROOT / "home-manager/nixos/umbriel/power-mode.sh",
        )
    )

    def run_watcher(self, *, initial_profile="balanced", overview_events=(), ppd_events=()):
        bash = shutil.which("bash")
        self.assertIsNotNone(bash)
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            tools = tmp_path / "bin"
            tools.mkdir()
            for name in ("mktemp", "mkfifo", "rm", "sed"):
                real = shutil.which(name)
                self.assertIsNotNone(real)
                (tools / name).symlink_to(real)

            sleep_bin = tools / "sleep"
            sleep_bin.write_text("#!/bin/sh\nexit 0\n")
            sleep_bin.chmod(0o755)

            profile_file = tmp_path / "profile"
            profile_file.write_text(initial_profile)
            calls_file = tmp_path / "calls.jsonl"
            ov_events_file = tmp_path / "ov_events.json"
            ov_events_file.write_text(json.dumps(list(overview_events)))
            ppd_events_file = tmp_path / "ppd_events.json"
            ppd_events_file.write_text(json.dumps(list(ppd_events)))

            busctl = tools / "busctl"
            busctl.write_text(
                f"""#!{sys.executable}
import os, pathlib
profile = pathlib.Path(os.environ["PROFILE_FILE"]).read_text().strip()
print(f's "{{profile}}"')
"""
            )
            busctl.chmod(0o755)

            umbriel = tools / "umbriel"
            umbriel.write_text(
                f"""#!{sys.executable}
import json, os, pathlib, sys, time
if sys.argv[1:3] == ["subscribe", "overview"]:
    for ev in json.loads(pathlib.Path(os.environ["OV_EVENTS_FILE"]).read_text()):
        if ev.get("delay"):
            time.sleep(ev["delay"])
        print(json.dumps({{"event": "overview", "data": {{"mode": "workspaces", "open": ev["open"]}}}}), flush=True)
        with open(os.environ["CALLS"], "a") as f:
            f.write(json.dumps(["overview", ev["open"]]) + "\\n")
        if ev.get("after"):
            time.sleep(ev["after"])
else:
    with open(os.environ["CALLS"], "a") as f:
        f.write(json.dumps(["umbriel", *sys.argv[1:]]) + "\\n")
"""
            )
            umbriel.chmod(0o755)

            gdbus = tools / "gdbus"
            gdbus.write_text(
                f"""#!{sys.executable}
import json, os, pathlib, time
profile_file = pathlib.Path(os.environ["PROFILE_FILE"])
for ev in json.loads(pathlib.Path(os.environ["PPD_EVENTS_FILE"]).read_text()):
    if ev.get("delay"):
        time.sleep(ev["delay"])
    if "profile" in ev:
        profile_file.write_text(ev["profile"])
    print(ev["line"], flush=True)
    with open(os.environ["CALLS"], "a") as f:
        f.write(json.dumps(["ppd", ev.get("profile", "")]) + "\\n")
    if ev.get("after"):
        time.sleep(ev["after"])
"""
            )
            gdbus.chmod(0o755)

            env = {
                "PATH": str(tools),
                "PROFILE_FILE": str(profile_file),
                "CALLS": str(calls_file),
                "OV_EVENTS_FILE": str(ov_events_file),
                "PPD_EVENTS_FILE": str(ppd_events_file),
            }
            result = subprocess.run(
                [bash, str(self.SCRIPT)],
                env=env,
                capture_output=True,
                text=True,
                timeout=10,
            )
            calls = [json.loads(line) for line in calls_file.read_text().splitlines()] if calls_file.exists() else []
            return result, calls

    def test_defers_vrr_change_while_overview_is_open(self):
        # Overview opens before profile toggles to power-saver; VRR config set
        # must wait until overview closes so Umbriel does not force-close it.
        overview_events = [
            {"open": False, "after": 0.10},
            {"open": True, "after": 0.30},
            {"open": False, "after": 0.15},
        ]
        ppd_events = [
            {
                "delay": 0.22,
                "profile": "power-saver",
                "line": "/net/hadess/PowerProfiles: PropertiesChanged ({'ActiveProfile': <'power-saver'>})",
                "after": 0.40,
            },
        ]
        result, calls = self.run_watcher(
            initial_profile="balanced",
            overview_events=overview_events,
            ppd_events=ppd_events,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        vrr_calls = [c for c in calls if c[:3] == ["umbriel", "config", "set"]]
        self.assertEqual(vrr_calls, [["umbriel", "config", "set", "output.eDP-1.vrr", '"disabled"']])
        close_idx = max(i for i, c in enumerate(calls) if c == ["overview", False])
        set_idx = calls.index(["umbriel", "config", "set", "output.eDP-1.vrr", '"disabled"'])
        self.assertGreater(set_idx, close_idx, calls)

    def test_coalesces_toggles_back_to_applied_state_while_open(self):
        # Switching balanced -> power-saver -> balanced while overview is open
        # must emit zero VRR config commands when overview closes.
        overview_events = [
            {"open": False, "after": 0.10},
            {"open": True, "after": 0.35},
            {"open": False, "after": 0.15},
        ]
        ppd_events = [
            {
                "delay": 0.18,
                "profile": "power-saver",
                "line": "/net/hadess/PowerProfiles: PropertiesChanged ({'ActiveProfile': <'power-saver'>})",
            },
            {
                "delay": 0.08,
                "profile": "balanced",
                "line": "/net/hadess/PowerProfiles: PropertiesChanged ({'ActiveProfile': <'balanced'>})",
                "after": 0.40,
            },
        ]
        result, calls = self.run_watcher(
            initial_profile="balanced",
            overview_events=overview_events,
            ppd_events=ppd_events,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        vrr_calls = [c for c in calls if c[0] == "umbriel" and "output.eDP-1.vrr" in c]
        # Only the initial startup unset (when overview snapshot was closed).
        self.assertEqual(vrr_calls, [["umbriel", "config", "unset", "output.eDP-1.vrr"]], calls)

    def test_startup_while_overview_open_waits_for_close(self):
        # Even the initial legacy mode unset and VRR sync must wait if overview
        # is already open at startup.
        overview_events = [
            {"open": True, "after": 0.20},
            {"open": False, "after": 0.15},
        ]
        ppd_events = [
            {"delay": 0.50, "line": "noop"},
        ]
        result, calls = self.run_watcher(
            initial_profile="power-saver",
            overview_events=overview_events,
            ppd_events=ppd_events,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        close_idx = calls.index(["overview", False])
        umbriel_indices = [i for i, c in enumerate(calls) if c[0] == "umbriel"]
        self.assertTrue(umbriel_indices, calls)
        self.assertTrue(all(i > close_idx for i in umbriel_indices), calls)


if __name__ == "__main__":
    unittest.main()
