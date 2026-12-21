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

  if [[ "$(uname -s)" == "Linux" ]]; then
    PKGS=()
    if [[ -n "${WAYLAND_DISPLAY:-}" ]] || ls "/run/user/$(id -u)"/wayland-* >/dev/null 2>&1; then
      if ! command -v wl-copy >/dev/null 2>&1 || ! command -v wl-paste >/dev/null 2>&1; then
        PKGS+=("wl-clipboard")
      fi
    elif ! command -v xclip >/dev/null 2>&1 && ! command -v xsel >/dev/null 2>&1; then
      PKGS+=("xclip")
    fi

    if ! command -v heif-convert >/dev/null 2>&1 && ! command -v magick >/dev/null 2>&1 && ! command -v convert >/dev/null 2>&1 && ! command -v ffmpeg >/dev/null 2>&1; then
      if command -v apt-get >/dev/null 2>&1; then
        PKGS+=("libheif-examples")
      elif command -v dnf >/dev/null 2>&1 || command -v zypper >/dev/null 2>&1; then
        PKGS+=("libheif-tools")
      elif command -v pacman >/dev/null 2>&1; then
        PKGS+=("libheif")
      fi
    fi

    if [[ "${#PKGS[@]}" -gt 0 ]]; then
      echo "Installing Linux dependencies: ${PKGS[*]}..."
      if command -v apt-get >/dev/null 2>&1; then
        sudo apt-get update -qq && sudo apt-get install -y "${PKGS[@]}"
        sudo apt-get install -y libheif-plugin-libde265 >/dev/null 2>&1 || true
      elif command -v dnf >/dev/null 2>&1; then
        sudo dnf install -y "${PKGS[@]}"
      elif command -v pacman >/dev/null 2>&1; then
        sudo pacman -Sy --noconfirm "${PKGS[@]}"
      elif command -v zypper >/dev/null 2>&1; then
        sudo zypper install -y "${PKGS[@]}"
      fi
    fi
  fi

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
