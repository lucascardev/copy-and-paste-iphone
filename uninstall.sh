#!/usr/bin/env bash
set -euo pipefail

if [[ -x "$HOME/.local/bin/clipsync" ]]; then
  "$HOME/.local/bin/clipsync" uninstall
fi

# Clean up any legacy Python installation
if command -v systemctl >/dev/null 2>&1; then
  systemctl --user disable --now clip-server.service 2>/dev/null || true
  rm -f "$HOME/.config/systemd/user/clip-server.service"
  systemctl --user daemon-reload 2>/dev/null || true
fi
rm -f "$HOME/.local/bin/clip-server.py"

echo "Uninstalled cleanly."
