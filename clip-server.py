#!/usr/bin/env python3
"""
Tailscale Clipboard Sync — Shared Clipboard, File Transfer & Mobile Companion App.

Endpoints (port 8787 by default):
  GET  /                      -> Mobile Companion Web App (PWA, Add to Home Screen)
  GET  /manifest.webmanifest  -> PWA Web App Manifest
  GET  /clip                  -> Returns PC clipboard (copied file, image, or text)
  POST /clip                  -> Receives text, image, or file from iPhone (raw or multipart)
  GET  /api/history           -> JSON list of recent transfers
  GET  /api/files/<name>      -> Download a file previously received in SAVE_DIR
  GET  /health                -> Service health check (JSON)

Security:
  Only accepts connections from localhost (127.0.0.1/::1) and Tailscale
  (100.64.0.0/10, fd7a:115c:a1e0::/48) unless CLIP_ALLOW_ALL_IPS=1.
"""

import collections
import email.parser
import email.policy
import glob
import ipaddress
import json
import mimetypes
import os
import re
import shutil
import subprocess
import sys
import time
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

HOST = os.environ.get("CLIP_HOST", "0.0.0.0")
PORT = int(os.environ.get("CLIP_PORT", "8787"))
SAVE_DIR = Path(os.environ.get("CLIP_SAVE_DIR", str(Path.home() / "Downloads" / "iPhone")))
ALLOW_ALL_IPS = os.environ.get("CLIP_ALLOW_ALL_IPS", "0") == "1"

HISTORY: collections.deque[dict] = collections.deque(maxlen=25)

ALLOWED_NETWORKS = [
    ipaddress.ip_network("127.0.0.0/8"),
    ipaddress.ip_network("::1/128"),
    ipaddress.ip_network("100.64.0.0/10"),        # Tailscale IPv4 CGNAT
    ipaddress.ip_network("fd7a:115c:a1e0::/48"),  # Tailscale IPv6 ULA
]

MAGIC_SIGNATURES = [
    (b"\x89PNG\r\n\x1a\n", "image/png", ".png"),
    (b"\xff\xd8\xff", "image/jpeg", ".jpg"),
    (b"GIF87a", "image/gif", ".gif"),
    (b"GIF89a", "image/gif", ".gif"),
    (b"%PDF-", "application/pdf", ".pdf"),
    (b"PK\x03\x04", "application/zip", ".zip"),
    (b"\x1f\x8b\x08", "application/gzip", ".gz"),
]

PWA_MANIFEST = {
    "name": "ClipSync — PC ↔ iPhone",
    "short_name": "ClipSync",
    "start_url": "/",
    "display": "standalone",
    "background_color": "#0b0f19",
    "theme_color": "#0b0f19",
    "description": "Shared clipboard and file transfer over Tailscale",
}

COMPANION_HTML = """<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover" />
  <meta name="apple-mobile-web-app-capable" content="yes" />
  <meta name="apple-mobile-web-app-status-bar-style" content="black-translucent" />
  <meta name="apple-mobile-web-app-title" content="ClipSync" />
  <meta name="theme-color" content="#0b0f19" />
  <link rel="manifest" href="/manifest.webmanifest" />
  <title>ClipSync — PC ↔ iPhone</title>
  <style>
    :root {
      --bg: #0b0f19;
      --card: #131a2a;
      --border: #232f47;
      --text: #eef2ff;
      --muted: #94a3b8;
      --accent: #38bdf8;
      --accent2: #22c55e;
      --danger: #f87171;
      --radius: 16px;
    }
    * { box-sizing: border-box; -webkit-tap-highlight-color: transparent; }
    body {
      margin: 0;
      font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", Roboto, sans-serif;
      background: var(--bg);
      color: var(--text);
      padding: calc(16px + env(safe-area-inset-top)) 16px calc(28px + env(safe-area-inset-bottom));
      max-width: 560px;
      margin-inline: auto;
    }
    header {
      display: flex;
      align-items: center;
      justify-content: space-between;
      margin-bottom: 18px;
    }
    h1 { font-size: 1.25rem; margin: 0; letter-spacing: -0.02em; }
    .pill {
      font-size: 0.78rem;
      padding: 5px 10px;
      border-radius: 999px;
      background: rgba(34, 197, 94, 0.14);
      color: var(--accent2);
      border: 1px solid rgba(34, 197, 94, 0.35);
    }
    .pill.offline {
      background: rgba(248, 113, 113, 0.14);
      color: var(--danger);
      border-color: rgba(248, 113, 113, 0.35);
    }
    .card {
      background: var(--card);
      border: 1px solid var(--border);
      border-radius: var(--radius);
      padding: 16px;
      margin-bottom: 14px;
    }
    .card h2 {
      font-size: 0.9rem;
      text-transform: uppercase;
      letter-spacing: 0.06em;
      color: var(--muted);
      margin: 0 0 12px;
    }
    .grid {
      display: grid;
      grid-template-columns: 1fr 1fr;
      gap: 10px;
    }
    button, .btn-label {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      gap: 8px;
      width: 100%;
      padding: 14px 12px;
      border-radius: 12px;
      border: 1px solid var(--border);
      background: #1b253b;
      color: var(--text);
      font-size: 0.95rem;
      font-weight: 600;
      cursor: pointer;
      transition: transform 0.08s ease, background 0.15s ease;
    }
    button:active, .btn-label:active { transform: scale(0.98); }
    button.primary {
      background: linear-gradient(135deg, #0284c7, #2563eb);
      border-color: transparent;
    }
    button.green {
      background: linear-gradient(135deg, #16a34a, #059669);
      border-color: transparent;
    }
    textarea {
      width: 100%;
      min-height: 92px;
      border-radius: 12px;
      border: 1px solid var(--border);
      background: #0d1322;
      color: var(--text);
      padding: 12px;
      font: inherit;
      font-size: 0.95rem;
      resize: vertical;
      margin-bottom: 10px;
    }
    input[type="file"] { display: none; }
    .status {
      min-height: 22px;
      font-size: 0.88rem;
      color: var(--accent);
      margin-top: 8px;
      word-break: break-word;
    }
    .status.err { color: var(--danger); }
    .history-item {
      display: flex;
      justify-content: space-between;
      align-items: center;
      gap: 10px;
      padding: 10px 0;
      border-top: 1px solid var(--border);
      font-size: 0.88rem;
    }
    .history-item:first-child { border-top: none; padding-top: 0; }
    .meta { color: var(--muted); font-size: 0.76rem; margin-top: 2px; }
    .preview { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 340px; }
    a.dl { color: var(--accent); text-decoration: none; font-weight: 600; white-space: nowrap; }
    #pcPreviewBox {
      display: none;
      margin-top: 10px;
      padding: 10px;
      border-radius: 10px;
      background: #0d1322;
      border: 1px solid var(--border);
      font-size: 0.88rem;
      white-space: pre-wrap;
      word-break: break-word;
    }
    #pcPreviewBox img { max-width: 100%; border-radius: 8px; display: block; margin-top: 6px; }
  </style>
</head>
<body>
  <header>
    <h1>ClipSync</h1>
    <span id="healthPill" class="pill">Checking…</span>
  </header>

  <section class="card">
    <h2>Quick Actions</h2>
    <div class="grid">
      <button class="primary" onclick="sendClipboardFromPhone()">Phone → PC</button>
      <button class="green" onclick="getFromPC()">PC → Phone</button>
      <label class="btn-label" for="fileInput">Send File / Photo</label>
      <button onclick="downloadFromPC()">Save PC File</button>
    </div>
    <input id="fileInput" type="file" multiple onchange="uploadFiles(this.files)" />
    <div id="status" class="status"></div>
    <div id="pcPreviewBox"></div>
  </section>

  <section class="card">
    <h2>Send Text to PC</h2>
    <textarea id="textBox" placeholder="Type or paste text here to copy onto your PC…"></textarea>
    <button class="primary" onclick="sendTypedText()">Copy to PC Clipboard</button>
  </section>

  <section class="card">
    <h2>Recent Activity</h2>
    <div id="historyList" class="meta">No transfers yet in this session.</div>
  </section>

  <script>
    const statusEl = document.getElementById("status");
    const previewEl = document.getElementById("pcPreviewBox");
    const pillEl = document.getElementById("healthPill");

    function setStatus(msg, isErr = false) {
      statusEl.textContent = msg;
      statusEl.className = isErr ? "status err" : "status";
    }

    async function checkHealth() {
      try {
        const res = await fetch("/health");
        const data = await res.json();
        if (data.status === "ok" && data.wl_copy && data.wl_paste) {
          pillEl.textContent = "Connected";
          pillEl.className = "pill";
        } else {
          pillEl.textContent = "wl-clipboard missing";
          pillEl.className = "pill offline";
        }
      } catch {
        pillEl.textContent = "Offline";
        pillEl.className = "pill offline";
      }
    }

    async function sendTypedText() {
      const text = document.getElementById("textBox").value;
      if (!text) return setStatus("Enter some text first.", true);
      setStatus("Sending text to PC…");
      try {
        const res = await fetch("/clip", {
          method: "POST",
          headers: { "Content-Type": "text/plain; charset=utf-8" },
          body: text,
        });
        const msg = await res.text();
        if (!res.ok) throw new Error(msg);
        setStatus("Copied to PC clipboard!");
        document.getElementById("textBox").value = "";
        loadHistory();
      } catch (e) {
        setStatus("Error: " + e.message, true);
      }
    }

    async function sendClipboardFromPhone() {
      if (!navigator.clipboard || !navigator.clipboard.readText) {
        setStatus("Paste in the text box below (iOS Safari restricts direct clipboard read over HTTP).", true);
        document.getElementById("textBox").focus();
        return;
      }
      try {
        const text = await navigator.clipboard.readText();
        if (!text) return setStatus("Phone clipboard is empty.", true);
        document.getElementById("textBox").value = text;
        await sendTypedText();
      } catch {
        setStatus("Tap the text box below and paste (iOS requires paste permission on HTTP).", true);
        document.getElementById("textBox").focus();
      }
    }

    async function getFromPC() {
      setStatus("Fetching PC clipboard…");
      previewEl.style.display = "none";
      previewEl.innerHTML = "";
      try {
        const res = await fetch("/clip");
        if (!res.ok) throw new Error(await res.text());
        const ctype = (res.headers.get("Content-Type") || "").toLowerCase();
        if (ctype.startsWith("text/")) {
          const text = await res.text();
          previewEl.textContent = text || "(empty clipboard)";
          previewEl.style.display = "block";
          if (navigator.clipboard && navigator.clipboard.writeText && text) {
            try {
              await navigator.clipboard.writeText(text);
              setStatus("Copied PC text to phone clipboard!");
            } catch {
              setStatus("Fetched PC text (tap and copy below).");
            }
          } else {
            setStatus("Fetched PC text.");
          }
        } else if (ctype.startsWith("image/")) {
          const blob = await res.blob();
          const url = URL.createObjectURL(blob);
          const img = document.createElement("img");
          img.src = url;
          previewEl.appendChild(img);
          previewEl.style.display = "block";
          setStatus("Fetched image from PC (long-press to save).");
        } else {
          const blob = await res.blob();
          triggerBlobDownload(blob, filenameFromHeaders(res.headers) || "pc-file");
          setStatus("Downloaded file from PC!");
        }
        loadHistory();
      } catch (e) {
        setStatus("Error: " + e.message, true);
      }
    }

    async function downloadFromPC() {
      setStatus("Downloading file from PC…");
      try {
        const res = await fetch("/clip");
        if (!res.ok) throw new Error(await res.text());
        const blob = await res.blob();
        const name = filenameFromHeaders(res.headers) || "clipboard-item";
        triggerBlobDownload(blob, name);
        setStatus("Saved: " + name);
        loadHistory();
      } catch (e) {
        setStatus("Error: " + e.message, true);
      }
    }

    async function uploadFiles(files) {
      if (!files || !files.length) return;
      for (const file of files) {
        setStatus(`Uploading ${file.name}…`);
        try {
          const res = await fetch("/clip", {
            method: "POST",
            headers: {
              "Content-Type": file.type || "application/octet-stream",
              "X-Filename": encodeURIComponent(file.name),
            },
            body: file,
          });
          const msg = await res.text();
          if (!res.ok) throw new Error(msg);
          setStatus(`Sent ${file.name} to PC!`);
        } catch (e) {
          setStatus(`Failed ${file.name}: ${e.message}`, true);
        }
      }
      document.getElementById("fileInput").value = "";
      loadHistory();
    }

    function filenameFromHeaders(headers) {
      const xf = headers.get("X-Filename");
      if (xf) return decodeURIComponent(xf);
      const cd = headers.get("Content-Disposition") || "";
      const m = cd.match(/filename="([^"]+)"/i);
      return m ? m[1] : null;
    }

    function triggerBlobDownload(blob, filename) {
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 5000);
    }

    async function loadHistory() {
      try {
        const res = await fetch("/api/history");
        const items = await res.json();
        const list = document.getElementById("historyList");
        if (!items.length) {
          list.innerHTML = '<div class="meta">No transfers yet in this session.</div>';
          return;
        }
        list.innerHTML = items.map(it => {
          const link = it.file ? `<a class="dl" href="/api/files/${encodeURIComponent(it.file)}">Download</a>` : "";
          return `<div class="history-item">
            <div>
              <div class="preview">${escapeHtml(it.summary)}</div>
              <div class="meta">${it.direction} · ${it.kind} · ${it.time}</div>
            </div>
            ${link}
          </div>`;
        }).join("");
      } catch {}
    }

    function escapeHtml(s) {
      return String(s).replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
    }

    checkHealth();
    loadHistory();
  </script>
</body>
</html>
"""


def record_history(direction: str, kind: str, summary: str, file_name: str | None = None) -> None:
    HISTORY.appendleft({
        "time": time.strftime("%H:%M:%S"),
        "direction": direction,
        "kind": kind,
        "summary": summary[:120],
        "file": file_name,
    })


def is_allowed_ip(client_ip: str) -> bool:
    if ALLOW_ALL_IPS:
        return True
    try:
        addr = ipaddress.ip_address(client_ip)
        if isinstance(addr, ipaddress.IPv6Address) and addr.ipv4_mapped:
            addr = addr.ipv4_mapped
        return any(addr in net for net in ALLOWED_NETWORKS)
    except ValueError:
        return False


def wayland_env() -> dict:
    env = os.environ.copy()
    uid = os.getuid()
    runtime_dir = env.get("XDG_RUNTIME_DIR") or f"/run/user/{uid}"
    env["XDG_RUNTIME_DIR"] = runtime_dir
    if not env.get("WAYLAND_DISPLAY"):
        sockets = sorted(glob.glob(os.path.join(runtime_dir, "wayland-*")))
        sockets = [os.path.basename(s) for s in sockets if not s.endswith(".lock")]
        if sockets:
            env["WAYLAND_DISPLAY"] = sockets[0]
    return env


def notify(title: str, body: str) -> None:
    if shutil.which("notify-send"):
        try:
            subprocess.Popen(
                ["notify-send", "-a", "ClipSync", title, body],
                env=wayland_env(),
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
        except Exception:
            pass


def wl_paste_types() -> list[str]:
    res = subprocess.run(
        ["wl-paste", "--list-types"],
        env=wayland_env(),
        capture_output=True,
        text=True,
        timeout=5,
    )
    if res.returncode != 0:
        return []
    return [line.strip() for line in res.stdout.splitlines() if line.strip()]


def wl_paste_bytes(mime_type: str | None = None, no_newline: bool = False) -> bytes:
    cmd = ["wl-paste"]
    if no_newline:
        cmd.append("--no-newline")
    if mime_type:
        cmd.extend(["--type", mime_type])
    res = subprocess.run(cmd, env=wayland_env(), capture_output=True, timeout=15)
    if res.returncode != 0:
        raise RuntimeError(res.stderr.decode("utf-8", "ignore").strip() or "wl-paste failed")
    return res.stdout


def wl_copy_bytes(data: bytes, mime_type: str) -> None:
    proc = subprocess.Popen(
        ["wl-copy", "--type", mime_type],
        stdin=subprocess.PIPE,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        env=wayland_env(),
    )
    assert proc.stdin is not None
    proc.stdin.write(data)
    proc.stdin.close()
    proc.wait(timeout=5)


def detect_magic(data: bytes) -> tuple[str | None, str | None]:
    for sig, mime, ext in MAGIC_SIGNATURES:
        if data.startswith(sig):
            return mime, ext
    if len(data) >= 12 and data[:4] == b"RIFF" and data[8:12] == b"WEBP":
        return "image/webp", ".webp"
    if len(data) >= 12 and data[4:8] == b"ftyp":
        brand = data[8:12]
        if brand in (b"heic", b"heix", b"hevc", b"mif1", b"msf1"):
            return "image/heic", ".heic"
        return "video/mp4", ".mp4"
    return None, None


def sanitize_filename(name: str) -> str:
    name = urllib.parse.unquote(name)
    name = os.path.basename(name.strip().replace("\\", "/"))
    name = re.sub(r"[^\w.\- ()+]", "_", name)
    return name or f"iphone_{int(time.time())}"


def unique_path(directory: Path, filename: str) -> Path:
    directory.mkdir(parents=True, exist_ok=True)
    candidate = directory / filename
    if not candidate.exists():
        return candidate
    stem = candidate.stem
    suffix = candidate.suffix
    i = 1
    while True:
        alt = directory / f"{stem}_{i}{suffix}"
        if not alt.exists():
            return alt
        i += 1


def extract_filename_from_disposition(header_val: str | None) -> str | None:
    if not header_val:
        return None
    m = re.search(r"filename\*=UTF-8''([^;]+)", header_val, re.I)
    if m:
        return urllib.parse.unquote(m.group(1).strip('"'))
    m = re.search(r'filename="?([^";]+)"?', header_val, re.I)
    if m:
        return m.group(1).strip()
    return None


def parse_multipart(content_type: str, body: bytes) -> tuple[bytes, str | None, str | None]:
    header_block = f"Content-Type: {content_type}\r\nMIME-Version: 1.0\r\n\r\n".encode("utf-8")
    msg = email.parser.BytesParser(policy=email.policy.default).parsebytes(header_block + body)
    if msg.is_multipart():
        for part in msg.iter_parts():
            payload = part.get_payload(decode=True)
            if payload is not None:
                fname = part.get_filename()
                ctype = part.get_content_type()
                return payload, fname, ctype
    return body, None, None


class ClipHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt: str, *args) -> None:
        ts = time.strftime("%Y-%m-%d %H:%M:%S")
        sys.stdout.write(f"[{ts}] {self.client_address[0]} {fmt % args}\n")
        sys.stdout.flush()

    def _send(
        self,
        code: int,
        body: bytes,
        content_type: str = "text/plain; charset=utf-8",
        extra_headers: dict | None = None,
    ) -> None:
        self.send_response(code)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(body)))
        if extra_headers:
            for k, v in extra_headers.items():
                self.send_header(k, v)
        self.end_headers()
        self.wfile.write(body)

    def _check_access(self) -> bool:
        if not is_allowed_ip(self.client_address[0]):
            self._send(403, b"Forbidden: Tailscale/localhost only\n")
            return False
        return True

    def do_GET(self) -> None:
        if not self._check_access():
            return

        path = urllib.parse.urlparse(self.path).path

        if path in ("/", "/index.html"):
            self._send(200, COMPANION_HTML.encode("utf-8"), "text/html; charset=utf-8")
            return

        if path == "/manifest.webmanifest":
            self._send(200, json.dumps(PWA_MANIFEST).encode("utf-8"), "application/manifest+json")
            return

        if path == "/health":
            env = wayland_env()
            info = {
                "status": "ok",
                "wayland_display": env.get("WAYLAND_DISPLAY"),
                "wl_copy": bool(shutil.which("wl-copy")),
                "wl_paste": bool(shutil.which("wl-paste")),
                "save_dir": str(SAVE_DIR),
            }
            self._send(200, json.dumps(info, indent=2).encode("utf-8"), "application/json")
            return

        if path == "/api/history":
            self._send(200, json.dumps(list(HISTORY)).encode("utf-8"), "application/json")
            return

        if path.startswith("/api/files/"):
            rel = sanitize_filename(path[len("/api/files/"):])
            target = (SAVE_DIR / rel).resolve()
            if target.parent != SAVE_DIR.resolve() or not target.is_file():
                self._send(404, b"File not found\n")
                return
            mime, _ = mimetypes.guess_type(target.name)
            encoded = urllib.parse.quote(target.name)
            self._send(
                200,
                target.read_bytes(),
                mime or "application/octet-stream",
                {"Content-Disposition": f'attachment; filename="{target.name}"; filename*=UTF-8\'\'{encoded}'},
            )
            return

        if path.rstrip("/") != "/clip":
            self._send(404, b"Not found\n")
            return

        if not shutil.which("wl-paste"):
            self._send(500, b"wl-clipboard not installed (run: sudo apt install wl-clipboard)\n")
            return

        try:
            types = wl_paste_types()
            if not types:
                self._send(200, b"", "text/plain; charset=utf-8")
                return

            # 1. Copied local file from file manager
            if "text/uri-list" in types or "x-special/gnome-copied-files" in types:
                uri_type = "text/uri-list" if "text/uri-list" in types else "x-special/gnome-copied-files"
                raw_uris = wl_paste_bytes(uri_type).decode("utf-8", "ignore")
                for line in raw_uris.splitlines():
                    line = line.strip()
                    if line.startswith("file://"):
                        file_path = Path(urllib.parse.unquote(urllib.parse.urlparse(line).path))
                        if file_path.is_file():
                            data = file_path.read_bytes()
                            mime, _ = mimetypes.guess_type(file_path.name)
                            mime = mime or "application/octet-stream"
                            encoded_name = urllib.parse.quote(file_path.name)
                            record_history("PC → Phone", "file", file_path.name)
                            self._send(
                                200,
                                data,
                                mime,
                                {
                                    "Content-Disposition": f"attachment; filename=\"{file_path.name}\"; filename*=UTF-8''{encoded_name}",
                                    "X-Filename": encoded_name,
                                },
                            )
                            return

            # 2. Image in clipboard
            for img_mime, ext in [
                ("image/png", ".png"),
                ("image/jpeg", ".jpg"),
                ("image/webp", ".webp"),
                ("image/gif", ".gif"),
            ]:
                if img_mime in types:
                    data = wl_paste_bytes(img_mime)
                    record_history("PC → Phone", "image", f"clipboard{ext} ({len(data)//1024} KB)")
                    self._send(
                        200,
                        data,
                        img_mime,
                        {"Content-Disposition": f'inline; filename="clipboard{ext}"'},
                    )
                    return

            # 3. Text in clipboard
            text_mime = "text/plain;charset=utf-8" if "text/plain;charset=utf-8" in types else None
            data = wl_paste_bytes(text_mime, no_newline=True)
            preview = data.decode("utf-8", "ignore").strip().replace("\n", " ") or "(empty)"
            record_history("PC → Phone", "text", preview)
            self._send(200, data, "text/plain; charset=utf-8")

        except Exception as exc:
            self._send(500, f"Error reading clipboard: {exc}\n".encode("utf-8"))

    def do_POST(self) -> None:
        if not self._check_access():
            return

        path = urllib.parse.urlparse(self.path).path.rstrip("/")
        if path not in ("/clip", ""):
            self._send(404, b"Not found\n")
            return

        if not shutil.which("wl-copy"):
            self._send(500, b"wl-clipboard not installed (run: sudo apt install wl-clipboard)\n")
            return

        try:
            length = int(self.headers.get("Content-Length", "0"))
            raw_body = self.rfile.read(length) if length > 0 else b""
            content_type = self.headers.get("Content-Type", "")
            filename = (
                self.headers.get("X-Filename")
                or extract_filename_from_disposition(self.headers.get("Content-Disposition"))
            )

            data = raw_body
            part_ctype = content_type.split(";")[0].strip().lower() if content_type else ""

            if part_ctype == "multipart/form-data":
                data, mp_fname, mp_ctype = parse_multipart(content_type, raw_body)
                if mp_fname and not filename:
                    filename = mp_fname
                if mp_ctype:
                    part_ctype = mp_ctype.lower()

            if part_ctype == "application/json":
                try:
                    parsed = json.loads(data.decode("utf-8"))
                    if isinstance(parsed, dict) and "text" in parsed:
                        data = str(parsed["text"]).encode("utf-8")
                        part_ctype = "text/plain"
                except Exception:
                    pass

            magic_mime, magic_ext = detect_magic(data)
            effective_mime = magic_mime or part_ctype

            is_image = effective_mime.startswith("image/")
            is_explicit_non_text_file = bool(
                filename and Path(sanitize_filename(filename)).suffix.lower() not in ("", ".txt")
            )
            is_binary_magic = magic_mime is not None and not is_image

            if is_image:
                ext = magic_ext or mimetypes.guess_extension(effective_mime) or ".png"
                safe_name = sanitize_filename(filename or f"iphone_{time.strftime('%Y%m%d_%H%M%S')}{ext}")
                saved = unique_path(SAVE_DIR, safe_name)
                saved.write_bytes(data)
                wl_copy_bytes(data, effective_mime)
                record_history("Phone → PC", "image", saved.name, saved.name)
                notify("Image received from iPhone", f"Copied to clipboard & saved:\n{saved}")
                self._send(200, f"OK: image saved to {saved}\n".encode("utf-8"))
                return

            if is_binary_magic or is_explicit_non_text_file:
                ext = magic_ext or mimetypes.guess_extension(effective_mime) or ""
                safe_name = sanitize_filename(filename or f"iphone_{time.strftime('%Y%m%d_%H%M%S')}{ext}")
                saved = unique_path(SAVE_DIR, safe_name)
                saved.write_bytes(data)
                uri = f"file://{urllib.parse.quote(str(saved))}\n".encode("utf-8")
                wl_copy_bytes(uri, "text/uri-list")
                record_history("Phone → PC", "file", saved.name, saved.name)
                notify("File received from iPhone", f"Saved to:\n{saved}\n(Ready to Ctrl+V)")
                self._send(200, f"OK: file saved to {saved}\n".encode("utf-8"))
                return

            try:
                text = data.decode("utf-8")
            except UnicodeDecodeError:
                safe_name = sanitize_filename(filename or f"iphone_{time.strftime('%Y%m%d_%H%M%S')}.bin")
                saved = unique_path(SAVE_DIR, safe_name)
                saved.write_bytes(data)
                uri = f"file://{urllib.parse.quote(str(saved))}\n".encode("utf-8")
                wl_copy_bytes(uri, "text/uri-list")
                record_history("Phone → PC", "file", saved.name, saved.name)
                notify("File received from iPhone", f"Saved to:\n{saved}")
                self._send(200, f"OK: file saved to {saved}\n".encode("utf-8"))
                return

            wl_copy_bytes(text.encode("utf-8"), "text/plain;charset=utf-8")
            preview = text.strip().replace("\n", " ")
            if len(preview) > 80:
                preview = preview[:77] + "..."
            record_history("Phone → PC", "text", preview or "(empty)")
            notify("Text received from iPhone", preview or "(empty)")
            self._send(200, b"OK: text copied\n")

        except Exception as exc:
            self._send(500, f"Error handling POST /clip: {exc}\n".encode("utf-8"))

    do_PUT = do_POST


def main() -> None:
    SAVE_DIR.mkdir(parents=True, exist_ok=True)
    server = ThreadingHTTPServer((HOST, PORT), ClipHandler)
    print(f"ClipSync listening on http://{HOST}:{PORT} (API: /clip, App: /, Save dir: {SAVE_DIR})")
    sys.stdout.flush()
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()


if __name__ == "__main__":
    main()
