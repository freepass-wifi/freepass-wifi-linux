#!/usr/bin/env bash
set -euo pipefail

BIN_SRC="./bin/freepass-wifi"
USER_MODE=false

for arg in "$@"; do
  case "$arg" in
    --user)
      USER_MODE=true
      ;;
    *)
      BIN_SRC="$arg"
      ;;
  esac
done

BIN_DST="/usr/local/bin/freepass-wifi"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if [[ ! -f "$BIN_SRC" ]]; then
  echo "error: binary not found at $BIN_SRC (run 'make build' first)" >&2
  exit 1
fi

echo "Installing $BIN_DST..."
sudo install -m 0755 "$BIN_SRC" "$BIN_DST"

if [[ "$USER_MODE" == true ]]; then
  if command -v systemctl >/dev/null 2>&1; then
    USER_UNIT_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
    mkdir -p "$USER_UNIT_DIR"
    echo "Installing systemd user service..."
    install -m 0644 "$SCRIPT_DIR/systemd/freepass-wifi-user.service" "$USER_UNIT_DIR/freepass-wifi.service"
    systemctl --user daemon-reload
    echo "Done. Run 'freepass-wifi on' to start."
  else
    echo "error: systemctl is required for --user installation" >&2
    exit 1
  fi
elif command -v systemctl >/dev/null 2>&1 && [[ -d /etc/systemd/system ]]; then
  echo "Installing systemd service..."
  sudo install -m 0644 "$SCRIPT_DIR/systemd/freepass-wifi.service" /etc/systemd/system/freepass-wifi.service
  sudo systemctl daemon-reload
  echo "Done. Run 'sudo freepass-wifi on' to start."
elif [[ -d /etc/NetworkManager/dispatcher.d ]]; then
  echo "Installing NetworkManager dispatcher hook..."
  sudo install -m 0755 "$SCRIPT_DIR/networkmanager/90-freepass-wifi" /etc/NetworkManager/dispatcher.d/90-freepass-wifi
  echo "Done. NetworkManager dispatcher hook is active."
else
  echo "Done. Run 'freepass-wifi run' to start the watcher."
fi
