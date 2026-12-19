#!/usr/bin/env python3
"""
Shared Clipboard & File Transfer Server for iPhone Shortcuts over Tailscale.

Endpoints (port 8787 by default):
  GET  /clip   -> Returns PC clipboard (copied file, image, or text)
  POST /clip   -> Receives text, image, or file from iPhone (raw body or multipart)
  GET  /health -> Service health check

Security:
  Only accepts connections from localhost (127.0.0.1/::1) and Tailscale
  (100.64.0.0/10, fd7a:115c:a1e0::/48).
"""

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
                ["notify-send", "-a", "iPhone Clipboard", title, body],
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
    # wl-copy forks into the background to serve Wayland clipboard requests;
    # close stdout/stderr pipes so subprocess.run doesn't wait on the background child.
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

    def _send(self, code: int, body: bytes, content_type: str = "text/plain; charset=utf-8", extra_headers: dict | None = None) -> None:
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

        path = urllib.parse.urlparse(self.path).path.rstrip("/")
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

        if path not in ("/clip", ""):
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

            # 1. Copied local file(s) from Nautilus / file manager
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

            # Handle multipart/form-data from iOS Shortcuts "Form" mode
            if part_ctype == "multipart/form-data":
                data, mp_fname, mp_ctype = parse_multipart(content_type, raw_body)
                if mp_fname and not filename:
                    filename = mp_fname
                if mp_ctype:
                    part_ctype = mp_ctype.lower()

            # Handle JSON {"text": "..."} just in case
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

            # Determine if this is an image, binary file, or plain text
            is_image = effective_mime.startswith("image/")
            is_explicit_non_text_file = bool(
                filename and Path(filename).suffix.lower() not in ("", ".txt")
            )
            is_binary_magic = magic_mime is not None and not is_image

            if is_image:
                ext = magic_ext or mimetypes.guess_extension(effective_mime) or ".png"
                safe_name = sanitize_filename(filename or f"iphone_{time.strftime('%Y%m%d_%H%M%S')}{ext}")
                saved = unique_path(SAVE_DIR, safe_name)
                saved.write_bytes(data)
                wl_copy_bytes(data, effective_mime)
                notify("Imagem recebida do iPhone", f"Copiada no clipboard e salva em:\n{saved}")
                self._send(200, f"OK: image saved to {saved}\n".encode("utf-8"))
                return

            if is_binary_magic or is_explicit_non_text_file:
                ext = magic_ext or mimetypes.guess_extension(effective_mime) or ""
                safe_name = sanitize_filename(filename or f"iphone_{time.strftime('%Y%m%d_%H%M%S')}{ext}")
                saved = unique_path(SAVE_DIR, safe_name)
                saved.write_bytes(data)
                uri = f"file://{urllib.parse.quote(str(saved))}\n".encode("utf-8")
                wl_copy_bytes(uri, "text/uri-list")
                notify("Arquivo recebido do iPhone", f"Salvo em:\n{saved}\n(Pronto para colar com Ctrl+V)")
                self._send(200, f"OK: file saved to {saved}\n".encode("utf-8"))
                return

            # Try decoding as UTF-8 text; if invalid UTF-8, treat as binary file
            try:
                text = data.decode("utf-8")
            except UnicodeDecodeError:
                safe_name = sanitize_filename(filename or f"iphone_{time.strftime('%Y%m%d_%H%M%S')}.bin")
                saved = unique_path(SAVE_DIR, safe_name)
                saved.write_bytes(data)
                uri = f"file://{urllib.parse.quote(str(saved))}\n".encode("utf-8")
                wl_copy_bytes(uri, "text/uri-list")
                notify("Arquivo recebido do iPhone", f"Salvo em:\n{saved}")
                self._send(200, f"OK: file saved to {saved}\n".encode("utf-8"))
                return

            wl_copy_bytes(text.encode("utf-8"), "text/plain;charset=utf-8")
            preview = text.strip().replace("\n", " ")
            if len(preview) > 80:
                preview = preview[:77] + "..."
            notify("Texto recebido do iPhone", preview or "(vazio)")
            self._send(200, b"OK: text copied\n")

        except Exception as exc:
            self._send(500, f"Error handling POST /clip: {exc}\n".encode("utf-8"))

    do_PUT = do_POST


def main() -> None:
    SAVE_DIR.mkdir(parents=True, exist_ok=True)
    server = ThreadingHTTPServer((HOST, PORT), ClipHandler)
    print(f"Clipboard server listening on http://{HOST}:{PORT}/clip (saving files to {SAVE_DIR})")
    sys.stdout.flush()
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()


if __name__ == "__main__":
    main()
