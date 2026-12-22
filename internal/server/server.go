package server

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lucascardev/copy-and-paste-iphone/internal/clipboard"
	"github.com/lucascardev/copy-and-paste-iphone/internal/notify"
	"github.com/lucascardev/copy-and-paste-iphone/internal/wifi"
)

//go:embed web/index.html
var companionHTML []byte

const (
	maxHistoryItems = 25
	defaultMaxBytes = 512 << 20 // 512 MiB
)

type Config struct {
	Host            string
	Port            int
	SaveDir         string
	AllowAllIPs     bool
	AllowHotspot    bool
	MaxUploadMB     int64
	Version         string
	Clipboard       clipboard.Backend
	NotifyFunc      func(title, body string)
	WiFiConnectFunc func(ssid, password string) error
	WiFiScanFunc    func() ([]wifi.Network, error)
}

type HistoryItem struct {
	Time      string `json:"time"`
	Direction string `json:"direction"`
	Kind      string `json:"kind"`
	Summary   string `json:"summary"`
	File      string `json:"file,omitempty"`
}

type Server struct {
	cfg      Config
	maxBytes int64
	mu       sync.RWMutex
	history  []HistoryItem
}

var allowedNetworks = mustParseCIDRs(
	"127.0.0.0/8",
	"::1/128",
	"100.64.0.0/10",        // Tailscale IPv4
	"fd7a:115c:a1e0::/48",  // Tailscale IPv6
	"172.20.10.0/28",       // Apple iPhone Personal Hotspot / USB Tethering
)

var hotspotNetworks = mustParseCIDRs(
	"10.42.0.0/24", // NetworkManager local offline hotspot
	"192.168.137.0/24",
)

var magicSignatures = []struct {
	sig  []byte
	mime string
	ext  string
}{
	{[]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, "image/png", ".png"},
	{[]byte{0xff, 0xd8, 0xff}, "image/jpeg", ".jpg"},
	{[]byte("GIF87a"), "image/gif", ".gif"},
	{[]byte("GIF89a"), "image/gif", ".gif"},
	{[]byte("%PDF-"), "application/pdf", ".pdf"},
	{[]byte{'P', 'K', 0x03, 0x04}, "application/zip", ".zip"},
	{[]byte{0x1f, 0x8b, 0x08}, "application/gzip", ".gz"},
}

var (
	reUnsafeChars  = regexp.MustCompile(`[^\w.\- ()+]`)
	reDispUTF8     = regexp.MustCompile(`(?i)filename\*=UTF-8''([^;]+)`)
	reDispFilename = regexp.MustCompile(`(?i)filename="?([^";]+)"?`)
)

func New(cfg Config) *Server {
	if cfg.Clipboard == nil {
		cfg.Clipboard = clipboard.New()
	}
	if cfg.NotifyFunc == nil {
		cfg.NotifyFunc = notify.Send
	}
	if cfg.WiFiConnectFunc == nil {
		cfg.WiFiConnectFunc = wifi.Connect
	}
	if cfg.WiFiScanFunc == nil {
		cfg.WiFiScanFunc = wifi.ScanNetworks
	}
	maxBytes := int64(defaultMaxBytes)
	if cfg.MaxUploadMB > 0 {
		maxBytes = cfg.MaxUploadMB << 20
	}
	return &Server{
		cfg:      cfg,
		maxBytes: maxBytes,
		history:  make([]HistoryItem, 0, maxHistoryItems),
	}
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(s.serveHTTP)
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	clientIP := extractClientIP(r.RemoteAddr)
	log.Printf("[%s] %s %s", clientIP, r.Method, r.URL.Path)

	if !s.isAllowedIP(clientIP) {
		writeBytes(w, http.StatusForbidden, "text/plain; charset=utf-8", []byte("Forbidden: Tailscale/localhost only\n"), nil)
		return
	}

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleGET(w, r)
	case http.MethodPost, http.MethodPut:
		s.handlePOST(w, r)
	default:
		writeBytes(w, http.StatusMethodNotAllowed, "text/plain; charset=utf-8", []byte("Method not allowed\n"), nil)
	}
}

func (s *Server) handleGET(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path

	switch {
	case path == "/" || path == "/index.html":
		writeBytes(w, http.StatusOK, "text/html; charset=utf-8", companionHTML, nil)
		return

	case path == "/manifest.webmanifest":
		manifest := map[string]string{
			"name":             "ClipSync — PC ↔ iPhone",
			"short_name":       "ClipSync",
			"start_url":        "/",
			"display":          "standalone",
			"background_color": "#0b0f19",
			"theme_color":      "#0b0f19",
			"description":      "Shared clipboard and file transfer over Tailscale",
		}
		b, _ := json.Marshal(manifest)
		writeBytes(w, http.StatusOK, "application/manifest+json", b, nil)
		return

	case path == "/health":
		ready := s.cfg.Clipboard.Ready()
		info := map[string]any{
			"status":            "ok",
			"version":           s.cfg.Version,
			"platform":          runtime.GOOS,
			"arch":              runtime.GOARCH,
			"clipboard_backend": s.cfg.Clipboard.Name(),
			"clipboard_ready":   ready,
			"offline_mode":      s.cfg.AllowHotspot,
			"wl_copy":           ready, // backward-compatible field for older clients
			"wl_paste":          ready,
			"save_dir":          s.cfg.SaveDir,
		}
		b, _ := json.MarshalIndent(info, "", "  ")
		writeBytes(w, http.StatusOK, "application/json", append(b, '\n'), nil)
		return

	case path == "/api/history":
		s.mu.RLock()
		items := make([]HistoryItem, len(s.history))
		copy(items, s.history)
		s.mu.RUnlock()
		b, _ := json.Marshal(items)
		writeBytes(w, http.StatusOK, "application/json", b, nil)
		return

	case path == "/api/wifi/networks":
		nets, err := s.cfg.WiFiScanFunc()
		if err != nil && len(nets) == 0 {
			nets = []wifi.Network{}
		}
		b, _ := json.Marshal(nets)
		writeBytes(w, http.StatusOK, "application/json", b, nil)
		return

	case strings.HasPrefix(path, "/api/files/"):
		s.handleFileDownload(w, path[len("/api/files/"):])
		return
	}

	if strings.TrimRight(path, "/") != "/clip" {
		writeBytes(w, http.StatusNotFound, "text/plain; charset=utf-8", []byte("Not found\n"), nil)
		return
	}

	if !s.cfg.Clipboard.Ready() {
		writeBytes(w, http.StatusInternalServerError, "text/plain; charset=utf-8", []byte(s.cfg.Clipboard.MissingHint()+"\n"), nil)
		return
	}

	item, err := s.cfg.Clipboard.Read()
	if err != nil {
		writeBytes(w, http.StatusInternalServerError, "text/plain; charset=utf-8", []byte(fmt.Sprintf("Error reading clipboard: %v\n", err)), nil)
		return
	}

	switch item.Kind {
	case clipboard.KindFile:
		encoded := url.PathEscape(item.Filename)
		s.recordHistory("PC → Phone", "file", item.Filename, "")
		writeBytes(w, http.StatusOK, item.MimeType, item.Data, map[string]string{
			"Content-Disposition": fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, item.Filename, encoded),
			"X-Filename":          encoded,
		})
	case clipboard.KindImage:
		fname := item.Filename
		if fname == "" {
			fname = "clipboard.png"
		}
		s.recordHistory("PC → Phone", "image", fmt.Sprintf("%s (%d KB)", fname, len(item.Data)/1024), "")
		writeBytes(w, http.StatusOK, item.MimeType, item.Data, map[string]string{
			"Content-Disposition": fmt.Sprintf(`inline; filename="%s"`, fname),
		})
	case clipboard.KindText:
		preview := strings.ReplaceAll(strings.TrimSpace(string(item.Data)), "\n", " ")
		if preview == "" {
			preview = "(empty)"
		}
		s.recordHistory("PC → Phone", "text", preview, "")
		writeBytes(w, http.StatusOK, "text/plain; charset=utf-8", item.Data, nil)
	default:
		writeBytes(w, http.StatusOK, "text/plain; charset=utf-8", nil, nil)
	}
}

func (s *Server) handleFileDownload(w http.ResponseWriter, rawName string) {
	rel := SanitizeFilename(rawName)
	baseDir, err := filepath.Abs(s.cfg.SaveDir)
	if err != nil {
		writeBytes(w, http.StatusNotFound, "text/plain; charset=utf-8", []byte("File not found\n"), nil)
		return
	}
	target := filepath.Join(baseDir, rel)
	if filepath.Dir(target) != baseDir {
		writeBytes(w, http.StatusNotFound, "text/plain; charset=utf-8", []byte("File not found\n"), nil)
		return
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		writeBytes(w, http.StatusNotFound, "text/plain; charset=utf-8", []byte("File not found\n"), nil)
		return
	}
	data, err := os.ReadFile(target)
	if err != nil {
		writeBytes(w, http.StatusInternalServerError, "text/plain; charset=utf-8", []byte("Error reading file\n"), nil)
		return
	}
	mt := mime.TypeByExtension(filepath.Ext(info.Name()))
	if mt == "" {
		mt = "application/octet-stream"
	}
	encoded := url.PathEscape(info.Name())
	writeBytes(w, http.StatusOK, mt, data, map[string]string{
		"Content-Disposition": fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, info.Name(), encoded),
	})
}

func (s *Server) handlePOST(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimRight(r.URL.Path, "/")
	if path == "/api/wifi" {
		s.handlePostWiFi(w, r)
		return
	}
	if path != "/clip" && path != "" {
		writeBytes(w, http.StatusNotFound, "text/plain; charset=utf-8", []byte("Not found\n"), nil)
		return
	}

	if !s.cfg.Clipboard.Ready() {
		writeBytes(w, http.StatusInternalServerError, "text/plain; charset=utf-8", []byte(s.cfg.Clipboard.MissingHint()+"\n"), nil)
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, s.maxBytes+1))
	if err != nil {
		writeBytes(w, http.StatusBadRequest, "text/plain; charset=utf-8", []byte(fmt.Sprintf("Error reading body: %v\n", err)), nil)
		return
	}
	if int64(len(rawBody)) > s.maxBytes {
		writeBytes(w, http.StatusRequestEntityTooLarge, "text/plain; charset=utf-8", []byte("Payload too large\n"), nil)
		return
	}

	contentType := r.Header.Get("Content-Type")
	filename := r.Header.Get("X-Filename")
	if filename == "" {
		filename = extractFilenameFromDisposition(r.Header.Get("Content-Disposition"))
	}

	data := rawBody
	partCType := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))

	if partCType == "multipart/form-data" {
		if mpData, mpName, mpType, ok := parseMultipartFirstPart(contentType, rawBody); ok {
			data = mpData
			if filename == "" && mpName != "" {
				filename = mpName
			}
			if mpType != "" {
				partCType = strings.ToLower(mpType)
			}
		}
	}

	if partCType == "application/json" {
		var parsed map[string]any
		if json.Unmarshal(data, &parsed) == nil {
			if txt, ok := parsed["text"]; ok {
				data = []byte(fmt.Sprint(txt))
				partCType = "text/plain"
			}
		}
	}

	magicMime, magicExt := DetectMagic(data)
	effectiveMime := magicMime
	if effectiveMime == "" {
		effectiveMime = partCType
	}

	isImage := strings.HasPrefix(effectiveMime, "image/")
	isExplicitNonTextFile := false
	if filename != "" {
		ext := strings.ToLower(filepath.Ext(SanitizeFilename(filename)))
		if ext != "" && ext != ".txt" {
			isExplicitNonTextFile = true
		}
	}
	isBinaryMagic := magicMime != "" && !isImage

	if isImage {
		ext := magicExt
		if ext == "" {
			ext = firstExtForMime(effectiveMime, ".png")
		}
		saveData := data
		saveExt := ext
		clipData := data
		clipMime := effectiveMime
		heicUnconverted := false

		if effectiveMime == "image/heic" || effectiveMime == "image/heif" {
			if pngBytes, ok, err := convertToPNG(data, effectiveMime); err == nil && ok {
				saveData = pngBytes
				saveExt = ".png"
				clipData = pngBytes
				clipMime = "image/png"
			} else {
				heicUnconverted = true
				log.Printf("warning: HEIC conversion unavailable (%v); saving original .heic", err)
			}
		} else if effectiveMime != "image/png" {
			if pngBytes, ok, err := convertToPNG(data, effectiveMime); err == nil && ok {
				clipData = pngBytes
				clipMime = "image/png"
			}
		}

		name := filename
		if name == "" {
			name = fmt.Sprintf("iphone_%s%s", time.Now().Format("20060102_150405"), saveExt)
		} else if saveExt == ".png" && (strings.HasSuffix(strings.ToLower(name), ".heic") || strings.HasSuffix(strings.ToLower(name), ".heif")) {
			name = strings.TrimSuffix(name, filepath.Ext(name)) + ".png"
		}
		saved, err := s.saveUniqueFile(SanitizeFilename(name), saveData)
		if err != nil {
			writeBytes(w, http.StatusInternalServerError, "text/plain; charset=utf-8", []byte(fmt.Sprintf("Error saving image: %v\n", err)), nil)
			return
		}
		if heicUnconverted {
			if err := s.cfg.Clipboard.WriteFile(saved); err != nil {
				log.Printf("warning: failed to copy HEIC file URI to clipboard: %v", err)
			}
			base := filepath.Base(saved)
			s.recordHistory("Phone → PC", "image", base+" (HEIC)", base)
			s.cfg.NotifyFunc("HEIC image saved", fmt.Sprintf("Saved to:\n%s\nInstall libheif-examples to auto-convert HEIC to PNG.", saved))
			writeBytes(w, http.StatusOK, "text/plain; charset=utf-8", []byte(fmt.Sprintf("OK: HEIC saved to %s (install libheif-examples for PNG clipboard)\n", saved)), nil)
			return
		}
		if err := s.cfg.Clipboard.WriteImage(clipData, clipMime); err != nil {
			log.Printf("warning: failed to copy image to clipboard: %v", err)
		}
		base := filepath.Base(saved)
		s.recordHistory("Phone → PC", "image", base, base)
		s.cfg.NotifyFunc("Image received from iPhone", fmt.Sprintf("Copied to clipboard & saved:\n%s", saved))
		writeBytes(w, http.StatusOK, "text/plain; charset=utf-8", []byte(fmt.Sprintf("OK: image saved to %s\n", saved)), nil)
		return
	}

	if isBinaryMagic || isExplicitNonTextFile {
		ext := magicExt
		if ext == "" {
			ext = firstExtForMime(effectiveMime, "")
		}
		name := filename
		if name == "" {
			name = fmt.Sprintf("iphone_%s%s", time.Now().Format("20060102_150405"), ext)
		}
		saved, err := s.saveUniqueFile(SanitizeFilename(name), data)
		if err != nil {
			writeBytes(w, http.StatusInternalServerError, "text/plain; charset=utf-8", []byte(fmt.Sprintf("Error saving file: %v\n", err)), nil)
			return
		}
		if err := s.cfg.Clipboard.WriteFile(saved); err != nil {
			log.Printf("warning: failed to copy file to clipboard: %v", err)
		}
		base := filepath.Base(saved)
		s.recordHistory("Phone → PC", "file", base, base)
		s.cfg.NotifyFunc("File received from iPhone", fmt.Sprintf("Saved to:\n%s\n(Ready to paste)", saved))
		writeBytes(w, http.StatusOK, "text/plain; charset=utf-8", []byte(fmt.Sprintf("OK: file saved to %s\n", saved)), nil)
		return
	}

	if !utf8.Valid(data) {
		name := filename
		if name == "" {
			name = fmt.Sprintf("iphone_%s.bin", time.Now().Format("20060102_150405"))
		}
		saved, err := s.saveUniqueFile(SanitizeFilename(name), data)
		if err != nil {
			writeBytes(w, http.StatusInternalServerError, "text/plain; charset=utf-8", []byte(fmt.Sprintf("Error saving binary file: %v\n", err)), nil)
			return
		}
		if err := s.cfg.Clipboard.WriteFile(saved); err != nil {
			log.Printf("warning: failed to copy file to clipboard: %v", err)
		}
		base := filepath.Base(saved)
		s.recordHistory("Phone → PC", "file", base, base)
		s.cfg.NotifyFunc("File received from iPhone", fmt.Sprintf("Saved to:\n%s", saved))
		writeBytes(w, http.StatusOK, "text/plain; charset=utf-8", []byte(fmt.Sprintf("OK: file saved to %s\n", saved)), nil)
		return
	}

	text := string(data)
	if err := s.cfg.Clipboard.WriteText(text); err != nil {
		writeBytes(w, http.StatusInternalServerError, "text/plain; charset=utf-8", []byte(fmt.Sprintf("Error writing clipboard: %v\n", err)), nil)
		return
	}
	preview := strings.ReplaceAll(strings.TrimSpace(text), "\n", " ")
	if len(preview) > 80 {
		preview = preview[:77] + "..."
	}
	if preview == "" {
		preview = "(empty)"
	}
	s.recordHistory("Phone → PC", "text", preview, "")
	s.cfg.NotifyFunc("Text received from iPhone", preview)
	writeBytes(w, http.StatusOK, "text/plain; charset=utf-8", []byte("OK: text copied\n"), nil)
}

func (s *Server) recordHistory(direction, kind, summary, fileName string) {
	if len(summary) > 120 {
		summary = summary[:120]
	}
	item := HistoryItem{
		Time:      time.Now().Format("15:04:05"),
		Direction: direction,
		Kind:      kind,
		Summary:   summary,
		File:      fileName,
	}
	s.mu.Lock()
	s.history = append([]HistoryItem{item}, s.history...)
	if len(s.history) > maxHistoryItems {
		s.history = s.history[:maxHistoryItems]
	}
	s.mu.Unlock()
}

func (s *Server) saveUniqueFile(filename string, data []byte) (string, error) {
	if err := os.MkdirAll(s.cfg.SaveDir, 0o755); err != nil {
		return "", err
	}
	candidate := filepath.Join(s.cfg.SaveDir, filename)
	if _, err := os.Stat(candidate); os.IsNotExist(err) {
		return candidate, os.WriteFile(candidate, data, 0o644)
	}
	ext := filepath.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	for i := 1; ; i++ {
		alt := filepath.Join(s.cfg.SaveDir, fmt.Sprintf("%s_%d%s", stem, i, ext))
		if _, err := os.Stat(alt); os.IsNotExist(err) {
			return alt, os.WriteFile(alt, data, 0o644)
		}
	}
}

func (s *Server) isAllowedIP(clientIP string) bool {
	if s.cfg.AllowAllIPs {
		return true
	}
	ip := net.ParseIP(clientIP)
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	for _, cidr := range allowedNetworks {
		if cidr.Contains(ip) {
			return true
		}
	}
	if s.cfg.AllowHotspot {
		for _, cidr := range hotspotNetworks {
			if cidr.Contains(ip) {
				return true
			}
		}
	}
	return false
}

func (s *Server) handlePostWiFi(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 16*1024))
	if err != nil {
		writeBytes(w, http.StatusBadRequest, "text/plain; charset=utf-8", []byte("Failed to read body\n"), nil)
		return
	}
	var payload struct {
		SSID     string `json:"ssid"`
		Password string `json:"password"`
		QR       string `json:"qr"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		payload.QR = strings.TrimSpace(string(raw))
	}
	if payload.QR != "" {
		if creds, ok := wifi.ParseQR(payload.QR); ok {
			payload.SSID = creds.SSID
			payload.Password = creds.Password
		}
	}
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(payload.SSID)), "WIFI:") {
		if creds, ok := wifi.ParseQR(payload.SSID); ok {
			payload.SSID = creds.SSID
			payload.Password = creds.Password
		}
	}
	payload.SSID = strings.TrimSpace(payload.SSID)
	if payload.SSID == "" {
		writeBytes(w, http.StatusBadRequest, "text/plain; charset=utf-8", []byte("Missing Wi-Fi SSID\n"), nil)
		return
	}

	s.recordHistory("Phone → PC", "wifi", "Connect to "+payload.SSID, "")
	s.cfg.NotifyFunc("Wi-Fi received from iPhone", "Connecting PC to "+payload.SSID+"…")

	// Respond first before switching Wi-Fi (switching Wi-Fi drops any active hotspot link)
	respBytes, _ := json.Marshal(map[string]string{
		"status": "connecting",
		"ssid":   payload.SSID,
	})
	writeBytes(w, http.StatusOK, "application/json", respBytes, nil)

	go func(ssid, pass string) {
		time.Sleep(400 * time.Millisecond)
		if err := s.cfg.WiFiConnectFunc(ssid, pass); err != nil {
			log.Printf("wifi connect error (%s): %v", ssid, err)
			s.cfg.NotifyFunc("Wi-Fi connection failed", fmt.Sprintf("%s: %v", ssid, err))
			return
		}
		log.Printf("Connected to Wi-Fi network: %s", ssid)
		s.cfg.NotifyFunc("Wi-Fi connected", "PC connected to "+ssid)
	}(payload.SSID, payload.Password)
}

func DetectMagic(data []byte) (string, string) {
	for _, m := range magicSignatures {
		if bytes.HasPrefix(data, m.sig) {
			return m.mime, m.ext
		}
	}
	if len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return "image/webp", ".webp"
	}
	if len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp")) {
		brand := string(data[8:12])
		switch brand {
		case "heic", "heix", "hevc", "mif1", "msf1":
			return "image/heic", ".heic"
		default:
			return "video/mp4", ".mp4"
		}
	}
	return "", ""
}

func SanitizeFilename(name string) string {
	if unescaped, err := url.PathUnescape(name); err == nil {
		name = unescaped
	}
	name = strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	name = filepath.Base(name)
	if name == "." || name == "/" || name == ".." {
		name = ""
	}
	name = reUnsafeChars.ReplaceAllString(name, "_")
	if name == "" {
		return fmt.Sprintf("iphone_%d", time.Now().Unix())
	}
	return name
}

func extractFilenameFromDisposition(val string) string {
	if val == "" {
		return ""
	}
	if m := reDispUTF8.FindStringSubmatch(val); len(m) > 1 {
		raw := strings.Trim(m[1], `"`)
		if u, err := url.PathUnescape(raw); err == nil {
			return u
		}
		return raw
	}
	if m := reDispFilename.FindStringSubmatch(val); len(m) > 1 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func parseMultipartFirstPart(contentType string, body []byte) ([]byte, string, string, bool) {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, "", "", false
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, "", "", false
	}
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	part, err := mr.NextPart()
	if err != nil {
		return nil, "", "", false
	}
	defer part.Close()
	data, err := io.ReadAll(part)
	if err != nil {
		return nil, "", "", false
	}
	ct := strings.Split(part.Header.Get("Content-Type"), ";")[0]
	return data, part.FileName(), strings.TrimSpace(ct), true
}

func firstExtForMime(mt, fallback string) string {
	if exts, err := mime.ExtensionsByType(mt); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return fallback
}

func extractClientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return strings.Trim(remoteAddr, "[]")
	}
	return host
}

func writeBytes(w http.ResponseWriter, code int, contentType string, body []byte, extra map[string]string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))
	for k, v := range extra {
		w.Header().Set(k, v)
	}
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

func mustParseCIDRs(cidrs ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, c := range cidrs {
		_, netw, err := net.ParseCIDR(c)
		if err != nil {
			panic(err)
		}
		out = append(out, netw)
	}
	return out
}
