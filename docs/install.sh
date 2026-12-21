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

# Install clipboard helper on Linux if missing
if [ "$OS" = "linux" ]; then
  NEED_PKG=""
  if [ -n "${WAYLAND_DISPLAY:-}" ] || ls "/run/user/$(id -u)"/wayland-* >/dev/null 2>&1; then
    if ! command -v wl-copy >/dev/null 2>&1 || ! command -v wl-paste >/dev/null 2>&1; then
      NEED_PKG="wl-clipboard"
    fi
  elif ! command -v xclip >/dev/null 2>&1 && ! command -v xsel >/dev/null 2>&1; then
    NEED_PKG="xclip"
  fi

  if [ -n "$NEED_PKG" ]; then
    echo "[1/3] Installing ${NEED_PKG}..."
    if command -v apt-get >/dev/null 2>&1; then
      sudo apt-get update -qq && sudo apt-get install -y "$NEED_PKG" libheif-examples || sudo apt-get install -y "$NEED_PKG"
    elif command -v dnf >/dev/null 2>&1; then
      sudo dnf install -y "$NEED_PKG" libheif-tools || sudo dnf install -y "$NEED_PKG"
    elif command -v pacman >/dev/null 2>&1; then
      sudo pacman -Sy --noconfirm "$NEED_PKG" libheif || sudo pacman -Sy --noconfirm "$NEED_PKG"
    elif command -v zypper >/dev/null 2>&1; then
      sudo zypper install -y "$NEED_PKG" libheif-tools || sudo zypper install -y "$NEED_PKG"
    else
      echo "Warning: Please install ${NEED_PKG} using your distro's package manager."
    fi
  else
    echo "[1/3] Clipboard backend already available."
  fi
else
  echo "[1/3] macOS detected — native NSPasteboard support built in."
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
