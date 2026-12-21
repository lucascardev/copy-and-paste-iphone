#!/usr/bin/env bash
set -euo pipefail

# ==============================================================================
# Local / Source Installer for ClipSync (Linux & macOS)
# ==============================================================================

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PORT="${CLIP_PORT:-8787}"
BIN_DIR="$HOME/.local/bin"

if command -v go >/dev/null 2>&1 && [[ -f "$SCRIPT_DIR/go.mod" ]]; then
  echo "=================================================="
  echo "  ClipSync — Building from source (Go)"
  echo "=================================================="
  mkdir -p "$BIN_DIR"
  (cd "$SCRIPT_DIR" && CGO_ENABLED=0 go build -ldflags="-s -w" -o "$BIN_DIR/clipsync" ./cmd/clipsync)
  chmod +x "$BIN_DIR/clipsync"

  if [[ "$(uname -s)" == "Linux" ]] && command -v ufw >/dev/null 2>&1 && systemctl is-active --quiet ufw 2>/dev/null; then
    echo "UFW is active — allowing port $PORT on tailscale0..."
    sudo ufw allow in on tailscale0 to any port "$PORT" proto tcp >/dev/null || true
  fi

  "$BIN_DIR/clipsync" install --port "$PORT"
else
  exec sh "$SCRIPT_DIR/docs/install.sh"
fi
