{ pkgs, ... }:
{
  event-watchers =
    pkgs.runCommand "event-watchers-tests"
      {
        LID_MONITOR_SCRIPT = ../modules/hardware/fprintd/lid-monitor.sh;
        POWER_PROFILE_AUTO_SWITCH_SCRIPT = ../modules/hardware/power-profile-auto-switch.sh;
        nativeBuildInputs = [
          pkgs.bash
          pkgs.coreutils
        ];
      }
      ''
        ${pkgs.python3}/bin/python3 -B -m unittest discover \
          -s ${./.} -p 'test_event_watchers.py'
        touch $out
      '';
}
