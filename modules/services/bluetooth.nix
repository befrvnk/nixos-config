{ pkgs, lib, ... }:

let
  bluetoothAutoOnAcScript = pkgs.writeShellScript "bluetooth-auto-on-ac" ''
    export PATH="${
      lib.makeBinPath [
        pkgs.bluez
        pkgs.coreutils
        pkgs.gnugrep
        pkgs.upower
      ]
    }"

    ${builtins.readFile ./bluetooth-auto-on-ac.sh}
  '';
in
{
  # Enable Bluetooth support (but off by default to save power)
  hardware.bluetooth = {
    enable = true;
    powerOnBoot = false; # Don't enable on boot - saves ~0.5W
  };

  # Enable UPower for battery information (needed for the bar).
  # BlueZ D-Bus access comes from hardware.bluetooth.enable; Noctalia and
  # adw-bluetooth handle interactive Bluetooth controls without blueman.
  services.upower.enable = true;

  # Turn Bluetooth on automatically when AC power is connected
  # Keeps the default off-on-boot behavior for battery savings
  systemd.services.bluetooth-auto-on-ac = {
    description = "Automatically power on Bluetooth when AC is connected";
    wantedBy = [ "multi-user.target" ];
    wants = [
      "bluetooth.service"
      "upower.service"
    ];
    after = [
      "bluetooth.service"
      "upower.service"
    ];

    serviceConfig = {
      Type = "simple";
      Restart = "always";
      RestartSec = "5s";
      ExecStart = "${bluetoothAutoOnAcScript}";
    };
  };
}
