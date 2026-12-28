{ pkgs, ... }:
{
  event-watchers =
    pkgs.runCommand "event-watchers-tests"
      {
        LID_MONITOR_SCRIPT = ../modules/hardware/fprintd/lid-monitor.sh;
        POWER_PROFILE_AUTO_SWITCH_SCRIPT = ../modules/hardware/power-profile-auto-switch.sh;
        AUDIO_IDLE_INHIBIT_SCRIPT = ../home-manager/nixos/audio-idle-inhibit/audio-idle-inhibit.sh;
        UMBRIEL_POWER_MODE_SCRIPT = ../home-manager/nixos/umbriel/power-mode.sh;
        nativeBuildInputs = [
          pkgs.bash
          pkgs.coreutils
          pkgs.gnused
        ];
      }
      ''
        ${pkgs.python3}/bin/python3 -B -m unittest discover \
          -s ${./.} -p 'test_event_watchers.py'
        touch $out
      '';
}
