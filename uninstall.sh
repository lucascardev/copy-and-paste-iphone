#!/usr/bin/env bash
set -euo pipefail

echo "Stopping and disabling clip-server.service..."
systemctl --user disable --now clip-server.service 2>/dev/null || true

rm -f "$HOME/.config/systemd/user/clip-server.service"
rm -f "$HOME/.local/bin/clip-server.py"
systemctl --user daemon-reload

echo "Uninstalled cleanly."
