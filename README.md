# ClipSync — Universal Clipboard & File Transfer (Linux, macOS, Windows ↔ iPhone)

[![Release](https://img.shields.io/github/v/release/lucascardev/copy-and-paste-iphone?style=flat-square&color=0284c7)](https://github.com/lucascardev/copy-and-paste-iphone/releases/latest)
[![Platforms](https://img.shields.io/badge/platforms-Linux%20%7C%20macOS%20%7C%20Windows%20%7C%20iPhone-22c55e?style=flat-square)](#1-line-install)
[![License: MIT](https://img.shields.io/badge/license-MIT-818cf8?style=flat-square)](LICENSE)

Private, zero-cloud, single-binary **shared clipboard**, **file transfer server**, and **mobile Companion Web App (PWA)** connecting **Linux (Wayland & X11)**, **macOS**, and **Windows** with your **iPhone** over your own **Tailscale** VPN.

> **Interactive Setup Website:** https://lucascardev.github.io/copy-and-paste-iphone/

---

## Why ClipSync?

- **Works on Any Computer:** Native clipboard, desktop notifications, and background auto-start on **Linux (Wayland & X11)**, **macOS**, and **Windows** — compiled into a single ~7 MB static binary with zero runtime dependencies.
- **Instant iPhone Pairing (QR Code):** Installing prints a terminal QR code for your Tailscale address. Scan it with your iPhone camera → **Share → Add to Home Screen** — no typing IPs.
- **Text, Images & Files Both Ways:**
  - **Phone → Computer (`POST /clip`):**
    - **Text & URLs** → copied directly to your computer's clipboard + desktop notification.
    - **Images** (PNG, JPEG, WebP, GIF, HEIC) → copied to your clipboard **and** saved to `~/Downloads/iPhone/`.
    - **Files** (PDF, ZIP, docs, videos, etc.) → saved to `~/Downloads/iPhone/` **and** copied to your clipboard so you can press `Ctrl+V` / `Cmd+V` anywhere.
  - **Computer → Phone (`GET /clip`):**
    - **Copied file** (in Files / Finder / Explorer) → streams the file with its original filename.
    - **Copied image** → streams the image bytes directly to your iPhone.
    - **Copied text** → returns UTF-8 text.
- **100% Private by Design:** Your clipboard never touches third-party cloud servers. The server only accepts traffic from `localhost` (`127.0.0.0/8`, `::1`) and your **Tailscale** network (`100.64.0.0/10`, `fd7a:115c:a1e0::/48`). Public Wi-Fi requests are rejected with `403 Forbidden`.

---

## 1-Line Install

### Linux (Wayland & X11) & macOS
```bash
curl -fsSL https://lucascardev.github.io/copy-and-paste-iphone/install.sh | sh
```
- Downloads the prebuilt binary for your OS/architecture (`amd64` or `arm64`).
- On Linux, automatically installs `wl-clipboard` (Wayland) or `xclip` (X11) and `libheif-examples` / `libheif-tools` (for auto-converting iPhone HEIC photos to PNG) if missing, and allows port `8787` on `tailscale0` if UFW is active.
- Registers auto-start (`systemd --user` on Linux, `LaunchAgent` on macOS), starts the server, and prints your iPhone pairing **QR code**.

### Windows (PowerShell)
```powershell
irm https://lucascardev.github.io/copy-and-paste-iphone/install.ps1 | iex
```
- Downloads `clipsync.exe` to `%LOCALAPPDATA%\clipsync`, adds it to your user `PATH`, registers hidden auto-start at login, starts the server, and prints your iPhone pairing **QR code**.

### Build From Source (requires Go 1.22+)
```bash
git clone https://github.com/lucascardev/copy-and-paste-iphone.git
cd copy-and-paste-iphone
./install.sh
```

---

## Prerequisite: Tailscale

Both your computer and iPhone need to be signed in to the same [Tailscale](https://tailscale.com/download) account:

1. Install Tailscale on your computer (`curl -fsSL https://tailscale.com/install.sh | sh && sudo tailscale up` on Linux, or download from [tailscale.com/download](https://tailscale.com/download) on macOS/Windows).
2. Install the **Tailscale** app on your iPhone and sign in to the same account.
3. *(Recommended)* Enable **MagicDNS** in your Tailscale Admin Console so you can use a friendly hostname like `http://my-laptop:8787` instead of an IP address.

---

## iPhone Setup (Two Ways)

### Option 1 — Built-in Companion Web App (No Setup Required)
1. Turn on Tailscale on your iPhone.
2. Scan the QR code printed by `clipsync install` (or run `clipsync status` anytime to show it again), or open `http://<YOUR_TAILSCALE_HOST>:8787/` in Safari.
3. Tap **Share → Add to Home Screen** for a native-feeling app with quick Phone ↔ PC buttons, multi-file upload, and live transfer history.

### Option 2 — 1-Tap Apple Shortcuts (Share Sheet, Widget & Action Button)
All 4 shortcuts talk to the same endpoint (`http://<YOUR_TAILSCALE_HOST>:8787/clip`):

| Shortcut | Actions |
| --- | --- |
| **Send Clipboard to PC** | 1. `Get clipboard`<br>2. `Get contents of http://<HOST>:8787/clip` → Method: `POST`, Request Body: `File` → `Clipboard` *(tap `Clipboard` → set **Type: Text** so copied URLs are sent as links instead of fetched webpage HTML)* |
| **Get Clipboard From PC** | 1. `Get contents of http://<HOST>:8787/clip` → Method: `GET`<br>2. `Copy Contents of URL to clipboard` |
| **Save File From PC** | 1. `Get contents of http://<HOST>:8787/clip` → Method: `GET`<br>2. `Save Contents of URL` |
| **Send File to PC** | 1. `Select Files`<br>2. `Get contents of http://<HOST>:8787/clip` → Method: `POST`, Request Body: `File` → `Files` |
| **Send Photo to PC** *(recommended for HEIC)* | 1. `Select Photos`<br>2. `Convert Image` → Format: `PNG`<br>3. `Get contents of http://<HOST>:8787/clip` → Method: `POST`, Request Body: `File` → `Converted Image` |

#### Auto-generating `.shortcut` files
You can generate all 4 `.shortcut` files (with an Apple **Import Question** for your Tailscale URL) using Python 3:

```bash
python3 tools/generate_shortcuts.py --host <YOUR_TAILSCALE_HOST> --port 8787
```

> **Apple iOS 15+ signing note:** iOS requires `.shortcut` files to be cryptographically signed before direct import (`shortcuts sign --mode anyone -i input.shortcut -o signed.shortcut` on macOS). Alternatively, build the 4 two-action shortcuts once on your iPhone (takes ~1 minute) and optionally share them via iCloud Links.

---

## CLI Commands

```bash
clipsync status      # Check server health, Tailscale URL, and display iPhone pairing QR code
clipsync offline     # Start Offline Hotspot mode (sync & receive Wi-Fi keys with no internet)
clipsync wifi        # Print a scannable QR code for this computer's current Wi-Fi
clipsync serve       # Run the HTTP server in the foreground
clipsync install     # Install/update background auto-start service and start it
clipsync uninstall   # Stop and remove background service and binary
clipsync version     # Print version, commit, and OS/architecture
```

---

## REST API

Build your own client (Android, Raycast, macOS, CLI scripts) against the same endpoints:

| Endpoint | Method | Description |
| --- | --- | --- |
| `/` | `GET` | Mobile Companion Web App (PWA) |
| `/manifest.webmanifest` | `GET` | Web App Manifest |
| `/clip` | `GET` | Returns computer clipboard (copied file, image, or UTF-8 text) |
| `/clip` | `POST` / `PUT` | Sends text, image, or file (raw body, `multipart/form-data`, or JSON `{"text": "..."}`) |
| `/api/history` | `GET` | JSON list of the 25 most recent transfers |
| `/api/files/<name>` | `GET` | Downloads a previously received file from `~/Downloads/iPhone` |
| `/api/wifi` | `POST` | Connects the computer to a Wi-Fi network (`{"ssid":"...","password":"..."}` or `WIFI:...` QR) |
| `/health` | `GET` | Health check JSON (version, OS/arch, clipboard backend, save directory) |

Quick CLI test from any device on your Tailscale network:
```bash
# Send text to your computer
curl -X POST http://<YOUR_TAILSCALE_HOST>:8787/clip -d "Hello from another device!"

# Read your computer's clipboard
curl http://<YOUR_TAILSCALE_HOST>:8787/clip
```

---

## Configuration

Override defaults via environment variables or flags on `clipsync serve`:

| Environment Variable | CLI Flag | Default | Description |
| --- | --- | --- | --- |
| `CLIP_HOST` | `--host` | `0.0.0.0` | Listen address |
| `CLIP_PORT` | `--port` | `8787` | Listen port |
| `CLIP_SAVE_DIR` | `--save-dir` | `~/Downloads/iPhone` | Directory for received images and files |
| `CLIP_ALLOW_ALL_IPS` | `--allow-all-ips` | `0` (`false`) | Set to `1` to disable the Tailscale/localhost IP allowlist |
| `CLIP_MAX_UPLOAD_MB` | `--max-upload-mb` | `512` | Maximum upload size in MiB |
| `CLIP_NO_STARTUP_NOTIFY` | `--quiet` | `0` (`false`) | Set to `1` to disable the startup desktop notification |

---

## Troubleshooting

- **iPhone cannot connect:**
  - Verify Tailscale is connected on both devices (`tailscale status`).
  - Run `clipsync status` on your computer to confirm the server is running.
  - **Linux (UFW):** `sudo ufw allow in on tailscale0 to any port 8787 proto tcp`
  - **Windows Firewall:** Allow TCP port `8787` inbound for Private/Tailscale networks.
- **Linux clipboard backend missing:** Install `wl-clipboard` (Wayland) or `xclip` (X11) using your distribution's package manager.
- **Uninstall:** Run `clipsync uninstall` on any OS (or `./uninstall.sh` from a cloned repo).

---

## Releases & Development

Run unit tests locally:
```bash
go test -v -race ./...
```

Publishing a tagged release automatically runs tests and builds binaries + SHA-256 checksums for Linux, macOS, and Windows (`amd64` & `arm64`) via [`.github/workflows/release.yml`](.github/workflows/release.yml):
```bash
git tag v1.0.0
git push origin v1.0.0
```

## License

[MIT](LICENSE)
