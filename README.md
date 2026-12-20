# Tailscale Clipboard Sync (Linux ↔ iPhone)

Private, zero-dependency shared clipboard, file transfer server, and mobile Companion Web App (PWA) for **Linux (Wayland)** and **iPhone** over your own **Tailscale** VPN.

> **Website / Interactive Setup Guide:** Enable **GitHub Pages** (`Settings → Pages → Branch: main, Folder: /docs`) to publish [`docs/index.html`](docs/index.html), where anyone can enter their own Tailscale IP or MagicDNS hostname to get personalized commands, Shortcut URLs, and a 1-tap Companion App link.

## Features

- **Built-in Mobile Companion Web App (`GET /`):** Open `http://<YOUR_TAILSCALE_HOST>:8787/` in iPhone Safari and tap **Share → Add to Home Screen** for a native-feeling PWA with quick copy/paste buttons, multi-file upload, file download, and live transfer history.
- **1-Tap Apple Shortcuts (`GET` & `POST /clip`):**
  - **`POST /clip`** (`Send Clipboard to PC` / `Send File to PC`):
    - **Text** → copied straight to the PC clipboard + desktop notification.
    - **Images** (PNG, JPEG, WebP, GIF, HEIC) → copied to the PC clipboard **and** saved to `~/Downloads/iPhone/`.
    - **Files** (PDF, ZIP, docs, etc.) → saved to `~/Downloads/iPhone/` **and** copied as a `file://` URI so you can press `Ctrl+V` anywhere.
  - **`GET /clip`** (`Get Clipboard From PC` / `Save File From PC`):
    - **Copied file** in Linux Files → streams the file with its original filename.
    - **Copied image** → streams the image bytes.
    - **Copied text** → returns UTF-8 text.
- **Tailscale-only security:** Only accepts requests from `127.0.0.0/8`, `::1`, `100.64.0.0/10` (Tailscale IPv4), and `fd7a:115c:a1e0::/48` (Tailscale IPv6). Public Wi-Fi traffic is rejected with `403 Forbidden`.
- **Zero Python dependencies:** Standard library only + `wl-clipboard`.
- **Auto-starts on login** via `systemd --user`.

## Quick Install (Linux Wayland)

```bash
git clone https://github.com/lucascardev/copy-and-paste-iphone.git
cd copy-and-paste-iphone
./install.sh
```

If Tailscale isn't installed yet:
```bash
curl -fsSL https://tailscale.com/install.sh | sh
sudo tailscale up
tailscale ip -4
```

> **Tip:** Enable **MagicDNS** in your Tailscale Admin Console so you can use `http://<your-pc-name>:8787` instead of memorizing an IP address.

## iPhone Setup

### Option 1 — Companion Web App (No Shortcuts Required)
1. Connect Tailscale on your iPhone.
2. Open `http://<YOUR_TAILSCALE_HOST>:8787/` in Safari.
3. Tap **Share → Add to Home Screen**.

### Option 2 — Apple Shortcuts
All 4 shortcuts use the same endpoint (`http://<YOUR_TAILSCALE_HOST>:8787/clip`):

| Shortcut | Actions |
| --- | --- |
| **Send Clipboard to PC** | 1. `Get clipboard`<br>2. `Get contents of http://<HOST>:8787/clip` → Method: `POST`, Request Body: `File` → `Clipboard` *(tap `Clipboard` → set **Type: Text** so copied URLs are sent as links instead of fetched webpage HTML)* |
| **Get Clipboard From PC** | 1. `Get contents of http://<HOST>:8787/clip` → Method: `GET`<br>2. `Copy Contents of URL to clipboard` |
| **Save File From PC** | 1. `Get contents of http://<HOST>:8787/clip` → Method: `GET`<br>2. `Save Contents of URL` |
| **Send File to PC** | 1. `Select Files`<br>2. `Get contents of http://<HOST>:8787/clip` → Method: `POST`, Request Body: `File` → `Files` |

#### Auto-generating `.shortcut` files
Run the included generator with your own Tailscale IP or MagicDNS hostname (or omit `--host` to auto-detect via `tailscale ip -4`):

```bash
python3 tools/generate_shortcuts.py --host <YOUR_TAILSCALE_HOST> --port 8787
```

This creates all 4 `.shortcut` files (with an Apple **Import Question** so users are prompted for their Tailscale URL on import) in `dist/shortcuts/`.

> **Apple iOS 15+ signing note:** iOS requires `.shortcut` files to be signed before direct import (`shortcuts sign --mode anyone -i input.shortcut -o signed.shortcut` on macOS). Alternatively, create the 4 shortcuts once on your iPhone, add an **Import Question** on the URL field, and publish the iCloud Share Links.

## REST API

| Endpoint | Method | Description |
| --- | --- | --- |
| `/` | `GET` | Mobile Companion Web App (PWA) |
| `/manifest.webmanifest` | `GET` | Web App Manifest |
| `/clip` | `GET` | Returns PC clipboard (copied file, image, or UTF-8 text) |
| `/clip` | `POST` | Sends text, image, or file (raw body, multipart form, or JSON `{"text": "..."}`) |
| `/api/history` | `GET` | JSON list of the 25 most recent transfers |
| `/api/files/<name>` | `GET` | Downloads a previously received file from `~/Downloads/iPhone` |
| `/health` | `GET` | Health check JSON |

## Configuration

Override defaults via environment variables in `~/.config/systemd/user/clip-server.service`:

| Variable | Default | Description |
| --- | --- | --- |
| `CLIP_HOST` | `0.0.0.0` | Listen address |
| `CLIP_PORT` | `8787` | Listen port |
| `CLIP_SAVE_DIR` | `~/Downloads/iPhone` | Directory for received images and files |
| `CLIP_ALLOW_ALL_IPS` | `0` | Set to `1` to disable the Tailscale/localhost IP allowlist |

## License

[MIT](LICENSE)
