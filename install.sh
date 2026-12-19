#!/usr/bin/env bash
set -euo pipefail

# ==============================================================================
# Installer for Tailscale Clipboard & File Sync Server (Linux Wayland -> iPhone)
# ==============================================================================

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BIN_DIR="$HOME/.local/bin"
SYSTEMD_USER_DIR="$HOME/.config/systemd/user"
PORT="${CLIP_PORT:-8787}"

echo "=================================================="
echo "  Tailscale Clipboard Sync — Installer"
echo "=================================================="

# 1. Install wl-clipboard if missing
if ! command -v wl-copy >/dev/null 2>&1 || ! command -v wl-paste >/dev/null 2>&1; then
  echo "[1/4] Installing wl-clipboard..."
  sudo apt-get update -qq
  sudo apt-get install -y wl-clipboard
else
  echo "[1/4] wl-clipboard already installed."
fi

# 2. Install server binary
echo "[2/4] Installing clip-server.py to $BIN_DIR..."
mkdir -p "$BIN_DIR" "$SYSTEMD_USER_DIR"
install -m 755 "$SCRIPT_DIR/clip-server.py" "$BIN_DIR/clip-server.py"

# 3. Install and enable systemd user service
echo "[3/4] Installing and starting systemd user service..."
cp "$SCRIPT_DIR/systemd/clip-server.service" "$SYSTEMD_USER_DIR/clip-server.service"
systemctl --user daemon-reload
systemctl --user enable --now clip-server.service

# 4. Configure UFW rule for Tailscale interface if UFW is active
if command -v ufw >/dev/null 2>&1 && systemctl is-active --quiet ufw; then
  echo "[4/4] UFW is active — allowing port $PORT on tailscale0..."
  sudo ufw allow in on tailscale0 to any port "$PORT" proto tcp >/dev/null || true
else
  echo "[4/4] UFW not active (skipping firewall rule)."
fi

sleep 1
echo ""
echo "=== Health Check ==="
curl -s "http://127.0.0.1:${PORT}/health" || true
echo ""
echo ""

if command -v tailscale >/dev/null 2>&1; then
  TS_IP="$(tailscale ip -4 2>/dev/null | head -n 1 || true)"
  if [[ -n "$TS_IP" ]]; then
    echo "Ready! Point your iPhone Shortcuts to:"
    echo "  http://${TS_IP}:${PORT}/clip"
  else
    echo "Tailscale is installed but not signed in yet. Run: sudo tailscale up"
  fi
else
  echo "Tailscale is not installed yet. Install it with:"
  echo "  curl -fsSL https://tailscale.com/install.sh | sh && sudo tailscale up"
fi
