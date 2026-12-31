#!/usr/bin/env bash
set -euo pipefail

umask 077

secrets_dir="/var/lib/zigbee-secrets"
z2m_dir="/var/lib/zigbee2mqtt"
z2m_pw_file="${secrets_dir}/mosquitto-z2m-password"
dash_pw_file="${secrets_dir}/mosquitto-dashboard-password"
secret_yaml="${z2m_dir}/secret.yaml"

generate_hex_password() {
  local target="$1"
  local tmp
  tmp="$(mktemp "${secrets_dir}/.tmp.XXXXXX")"
  od -An -N32 -tx1 /dev/urandom | tr -d ' \n' >"$tmp"
  printf '\n' >>"$tmp"
  chown root:mosquitto "$tmp"
  chmod 0640 "$tmp"
  mv -f "$tmp" "$target"
}

install -d -o root -g mosquitto -m 0750 "$secrets_dir"
install -d -o zigbee2mqtt -g zigbee2mqtt -m 0750 "$z2m_dir"

if [ ! -s "$z2m_pw_file" ]; then
  generate_hex_password "$z2m_pw_file"
fi

if [ ! -s "$dash_pw_file" ]; then
  generate_hex_password "$dash_pw_file"
fi

for f in devices.yaml groups.yaml; do
  target="${z2m_dir}/${f}"
  if [ ! -s "$target" ]; then
    tmp_yaml="$(mktemp "${z2m_dir}/.${f}.XXXXXX")"
    printf '{}\n' >"$tmp_yaml"
    chown zigbee2mqtt:zigbee2mqtt "$tmp_yaml"
    chmod 0640 "$tmp_yaml"
    mv -f "$tmp_yaml" "$target"
  fi
done

if [ ! -s "$secret_yaml" ]; then
  mqtt_password="$(tr -d '\r\n' <"$z2m_pw_file")"
  mapfile -t key_bytes < <(od -An -N16 -tu1 /dev/urandom | tr -s ' \n' '\n' | grep -E '^[0-9]+$')
  if [ "${#key_bytes[@]}" -ne 16 ]; then
    echo "Failed to generate 16-byte Zigbee network_key" >&2
    exit 1
  fi

  key_yaml=""
  for b in "${key_bytes[@]}"; do
    if [ -z "$key_yaml" ]; then
      key_yaml="$b"
    else
      key_yaml="${key_yaml}, ${b}"
    fi
  done

  tmp_secret="$(mktemp "${z2m_dir}/.secret.XXXXXX")"
  printf "mqtt_password: '%s'\nnetwork_key: [%s]\n" "$mqtt_password" "$key_yaml" >"$tmp_secret"
  chown zigbee2mqtt:zigbee2mqtt "$tmp_secret"
  chmod 0600 "$tmp_secret"
  mv -f "$tmp_secret" "$secret_yaml"
fi
