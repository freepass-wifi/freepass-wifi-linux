#!/bin/sh
# Installs freepass-wifi as a systemd user service without turning it on.
# Run 'freepass-wifi on' afterwards; on, off and status need no sudo.
#   ./install.sh [path/to/freepass-wifi]
set -eu

fail() {
  echo "error: $*" >&2
  exit 1
}

script_dir=$(cd "$(dirname "$0")" && pwd)
bin_src=${1:-$script_dir/freepass-wifi}
bin_dst=/usr/local/bin/freepass-wifi
unit_dir=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user

[ -f "$bin_src" ] || fail "binary not found at $bin_src (run 'make build' first)"
[ "$(id -u)" -ne 0 ] || fail "run as your own user, not root; it asks for sudo when needed"
command -v systemctl >/dev/null 2>&1 || fail "systemd is required"

echo "Installing $bin_dst..."
sudo install -m 0755 "$bin_src" "$bin_dst"

echo "Installing systemd user service..."
mkdir -p "$unit_dir"
cat >"$unit_dir/freepass-wifi.service" <<EOF
[Unit]
Description=KT_starbucks captive portal auto-consent agent
After=network.target

[Service]
Type=simple
ExecStart=$bin_dst run
Restart=on-failure
RestartSec=3

[Install]
WantedBy=default.target
EOF
systemctl --user daemon-reload || fail "cannot reach the systemd user manager"

echo "Installed. Run 'freepass-wifi on' to start."
