{
  lib,
  pkgs,
  ...
}:

let
  zigbee2mqttPort = 8080;
  mqttPort = 1883;
  secretsDir = "/var/lib/zigbee-secrets";
  z2mDataDir = "/var/lib/zigbee2mqtt";
  z2mPasswordFile = "${secretsDir}/mosquitto-z2m-password";
  dashboardPasswordFile = "${secretsDir}/mosquitto-dashboard-password";

  bootstrapScript = pkgs.writeShellScript "zigbee-bootstrap" ''
    export PATH="${
      lib.makeBinPath [
        pkgs.coreutils
        pkgs.gnugrep
      ]
    }"
    exec ${pkgs.bash}/bin/bash ${./scripts/zigbee-bootstrap.sh}
  '';
in
{
  # Expose only the Zigbee2MQTT web UI on the LAN; keep Mosquitto loopback-only.
  networking.firewall.allowedTCPPorts = [ zigbee2mqttPort ];

  # Stable /dev/zigbee symlink for the SONOFF ZBDongle-PMG24 (CP2102N bridge,
  # 10c4:ea60). Auto-starts Zigbee2MQTT when the dongle is plugged in.
  services = {
    udev.extraRules = ''
      SUBSYSTEM=="tty", ATTRS{idVendor}=="10c4", ATTRS{idProduct}=="ea60", GROUP="dialout", MODE="0660", SYMLINK+="zigbee", TAG+="systemd", ENV{SYSTEMD_WANTS}="zigbee2mqtt.service"
    '';

    mosquitto = {
      enable = true;
      persistence = true;
      listeners = [
        {
          address = "127.0.0.1";
          port = mqttPort;
          settings.allow_anonymous = false;
          users = {
            zigbee2mqtt = {
              passwordFile = z2mPasswordFile;
              acl = [ "readwrite zigbee2mqtt/#" ];
            };
            dashboard = {
              passwordFile = dashboardPasswordFile;
              acl = [ "read zigbee2mqtt/#" ];
            };
          };
        }
      ];
    };

    zigbee2mqtt = {
      enable = true;
      dataDir = z2mDataDir;
      settings = {
        devices = "devices.yaml";
        groups = "groups.yaml";
        homeassistant.enabled = false;
        permit_join = false;
        frontend = {
          enabled = true;
          host = "0.0.0.0";
          port = zigbee2mqttPort;
        };
        mqtt = {
          base_topic = "zigbee2mqtt";
          server = "mqtt://127.0.0.1:${toString mqttPort}";
          user = "zigbee2mqtt";
          password = "!secret.yaml mqtt_password";
        };
        serial = {
          port = "/dev/zigbee";
          adapter = "ember";
          baudrate = 115200;
          rtscts = false;
        };
        availability = {
          enabled = true;
        };
        # Retain last published states so battery-powered plant sensors appear
        # immediately after a broker or dashboard restart.
        device_options = {
          retain = true;
        };
        advanced = {
          channel = 25;
          network_key = "!secret.yaml network_key";
          last_seen = "ISO_8601";
          log_level = "info";
          log_output = [ "console" ];
        };
      };
    };
  };

  systemd.services = {
    zigbee-bootstrap = {
      description = "Generate local MQTT credentials and Zigbee network key";
      wantedBy = [ "multi-user.target" ];
      before = [
        "mosquitto.service"
        "zigbee2mqtt.service"
        "hermi-dashboard.service"
      ];
      serviceConfig = {
        Type = "oneshot";
        RemainAfterExit = true;
        UMask = "0077";
        ExecStart = bootstrapScript;
      };
    };

    mosquitto = {
      after = [ "zigbee-bootstrap.service" ];
      requires = [ "zigbee-bootstrap.service" ];
    };

    zigbee2mqtt = {
      after = [
        "mosquitto.service"
        "zigbee-bootstrap.service"
      ];
      wants = [ "mosquitto.service" ];
      requires = [ "zigbee-bootstrap.service" ];
      # Skip cleanly when the USB dongle is not plugged in yet.
      unitConfig.ConditionPathExists = "/dev/zigbee";
      serviceConfig.SupplementaryGroups = [ "dialout" ];
    };
  };
}
