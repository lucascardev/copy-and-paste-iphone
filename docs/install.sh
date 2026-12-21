#!/usr/bin/env sh
set -eu

REPO="lucascardev/copy-and-paste-iphone"
PORT="${CLIP_PORT:-8787}"
BIN_DIR="${HOME}/.local/bin"

echo "=================================================="
echo "  ClipSync — Universal Installer (Linux & macOS)"
echo "=================================================="

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

case "$OS" in
  linux)  OS="linux" ;;
  darwin) OS="darwin" ;;
  *)
    echo "Unsupported OS: $OS"
    exit 1
    ;;
esac

case "$ARCH" in
  x86_64|amd64)   ARCH="amd64" ;;
  aarch64|arm64)  ARCH="arm64" ;;
  *)
    echo "Unsupported architecture: $ARCH"
    exit 1
    ;;
esac

# Install clipboard helper and HEIC image converter on Linux if missing
if [ "$OS" = "linux" ]; then
  CLIP_PKG=""
  if [ -n "${WAYLAND_DISPLAY:-}" ] || ls "/run/user/$(id -u)"/wayland-* >/dev/null 2>&1; then
    if ! command -v wl-copy >/dev/null 2>&1 || ! command -v wl-paste >/dev/null 2>&1; then
      CLIP_PKG="wl-clipboard"
    fi
  elif ! command -v xclip >/dev/null 2>&1 && ! command -v xsel >/dev/null 2>&1; then
    CLIP_PKG="xclip"
  fi

  NEED_HEIC=0
  if ! command -v heif-convert >/dev/null 2>&1 && ! command -v magick >/dev/null 2>&1 && ! command -v convert >/dev/null 2>&1 && ! command -v ffmpeg >/dev/null 2>&1; then
    NEED_HEIC=1
  fi

  if [ -n "$CLIP_PKG" ] || [ "$NEED_HEIC" -eq 1 ]; then
    echo "[1/3] Installing Linux dependencies..."
    if command -v apt-get >/dev/null 2>&1; then
      PKGS="$CLIP_PKG"
      [ "$NEED_HEIC" -eq 1 ] && PKGS="$PKGS libheif-examples"
      # shellcheck disable=SC2086
      sudo apt-get update -qq && sudo apt-get install -y $PKGS
      # Ubuntu 24.04+ splits HEVC decoding into libheif-plugin-libde265
      if [ "$NEED_HEIC" -eq 1 ]; then
        sudo apt-get install -y libheif-plugin-libde265 >/dev/null 2>&1 || true
      fi
    elif command -v dnf >/dev/null 2>&1; then
      PKGS="$CLIP_PKG"
      [ "$NEED_HEIC" -eq 1 ] && PKGS="$PKGS libheif-tools"
      # shellcheck disable=SC2086
      sudo dnf install -y $PKGS
    elif command -v pacman >/dev/null 2>&1; then
      PKGS="$CLIP_PKG"
      [ "$NEED_HEIC" -eq 1 ] && PKGS="$PKGS libheif"
      # shellcheck disable=SC2086
      sudo pacman -Sy --noconfirm $PKGS
    elif command -v zypper >/dev/null 2>&1; then
      PKGS="$CLIP_PKG"
      [ "$NEED_HEIC" -eq 1 ] && PKGS="$PKGS libheif-tools"
      # shellcheck disable=SC2086
      sudo zypper install -y $PKGS
    else
      echo "Warning: Please install ${CLIP_PKG:-clipboard tool} and libheif using your distro's package manager."
    fi
  else
    echo "[1/3] Clipboard backend and HEIC converter already available."
  fi
else
  echo "[1/3] macOS detected — native NSPasteboard and sips (HEIC) support built in."
fi

mkdir -p "$BIN_DIR"
ASSET="clipsync-${OS}-${ARCH}"
URL="https://github.com/${REPO}/releases/latest/download/${ASSET}"
TARGET="${BIN_DIR}/clipsync"

echo "[2/3] Downloading ${ASSET}..."
if command -v curl >/dev/null 2>&1; then
  curl -fsSL "$URL" -o "${TARGET}.tmp"
elif command -v wget >/dev/null 2>&1; then
  wget -qO "${TARGET}.tmp" "$URL"
else
  echo "Error: curl or wget is required."
  exit 1
fi

chmod +x "${TARGET}.tmp"
mv "${TARGET}.tmp" "$TARGET"

# Configure UFW rule for Tailscale interface on Linux if active
if [ "$OS" = "linux" ] && command -v ufw >/dev/null 2>&1 && systemctl is-active --quiet ufw 2>/dev/null; then
  echo "Allowing port ${PORT} on tailscale0 in UFW..."
  sudo ufw allow in on tailscale0 to any port "$PORT" proto tcp >/dev/null 2>&1 || true
fi

echo "[3/3] Installing background service & starting ClipSync..."
"$TARGET" install --port "$PORT"

case ":${PATH}:" in
  *":${BIN_DIR}:"*) ;;
  *)
    echo ""
    echo "Tip: Add ${BIN_DIR} to your PATH to run 'clipsync status' from anywhere:"
    echo "  export PATH=\"\$HOME/.local/bin:\$PATH\""
    ;;
esac
