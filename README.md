# Tailscale Clipboard Sync (Linux ↔ iPhone Shortcuts)

Lightweight, zero-dependency Python 3 server that lets your **iPhone** share clipboard text, images, and files with your **Ubuntu/Linux (Wayland)** PC over **Tailscale VPN** using Apple Shortcuts.

## Features

- **Single endpoint (`http://<TAILSCALE_IP>:8787/clip`)** for all 4 iPhone Shortcuts:
  - **`POST /clip`** (`Send Clipboard to PC` / `Send file to PC`):
    - **Text** → copied directly to the PC clipboard + desktop notification.
    - **Images** (PNG, JPEG, WebP, GIF, HEIC) → copied to the PC clipboard **and** saved to `~/Downloads/iPhone/`.
    - **Files** (PDF, ZIP, docs, etc.) → saved to `~/Downloads/iPhone/` **and** copied as a `file://` URI so you can press `Ctrl+V` anywhere.
  - **`GET /clip`** (`Get Clipboard From PC` / `Save File From PC 2`):
    - **Copied file** in Ubuntu Files → streams the file with its original filename.
    - **Copied image** → streams the image bytes.
    - **Copied text** → returns UTF-8 text.
- **Tailscale-only security:** rejects connections outside `127.0.0.0/8`, `::1`, `100.64.0.0/10`, and `fd7a:115c:a1e0::/48` (`403 Forbidden`).
- **Auto-starts on login** via a `systemd --user` service.
- **Zero Python dependencies** (standard library only + `wl-clipboard`).

## Requirements

- Linux desktop running **Wayland** (Ubuntu 24.04 / 26.04 / 26.10, etc.)
- Python 3.10+
- `wl-clipboard` (installed automatically by `install.sh`)
- [Tailscale](https://tailscale.com/) connected on both PC and iPhone

## Quick Install

```bash
git clone git@github.com:lucascardev/tailscale-clipboard-sync.git
cd tailscale-clipboard-sync
./install.sh
```

If Tailscale isn't installed yet:
```bash
curl -fsSL https://tailscale.com/install.sh | sh
sudo tailscale up
tailscale ip -4
```

## iPhone Shortcuts Setup

Replace `<TAILSCALE_IP>` with your PC's Tailscale IP (or MagicDNS hostname):

| Shortcut | Actions |
| --- | --- |
| **Send Clipboard to PC** | 1. `Get clipboard`<br>2. `Get contents of http://<TAILSCALE_IP>:8787/clip` → Method: `POST`, Request Body: `File` → `Clipboard` |
| **Get Clipboard From PC** | 1. `Get contents of http://<TAILSCALE_IP>:8787/clip` → Method: `GET`<br>2. `Copy Contents of URL to clipboard` |
| **Save File From PC 2** | 1. `Get contents of http://<TAILSCALE_IP>:8787/clip` → Method: `GET`<br>2. `Save Contents of URL` |
| **Send file to PC** | 1. `Select Files`<br>2. `Get contents of http://<TAILSCALE_IP>:8787/clip` → Method: `POST`, Request Body: `File` → `Files` |

> **Tip:** In the [Tailscale Admin Console](https://login.tailscale.com/admin/machines), you can edit a new machine's IPv4 address to reuse your previous IP (e.g. `100.88.185.21`) so your existing Shortcuts keep working with zero edits.

## Configuration

You can customize behavior via environment variables in `~/.config/systemd/user/clip-server.service`:

| Variable | Default | Description |
| --- | --- | --- |
| `CLIP_HOST` | `0.0.0.0` | Listen address |
| `CLIP_PORT` | `8787` | Listen port |
| `CLIP_SAVE_DIR` | `~/Downloads/iPhone` | Directory where received images/files are saved |
| `CLIP_ALLOW_ALL_IPS` | `0` | Set to `1` to disable the Tailscale/localhost IP allowlist |

## Useful Commands

```bash
# Check service status & logs
systemctl --user status clip-server.service
journalctl --user -u clip-server.service -f

# Health check
curl http://127.0.0.1:8787/health

# Restart service
systemctl --user restart clip-server.service

# Uninstall
./uninstall.sh
```
