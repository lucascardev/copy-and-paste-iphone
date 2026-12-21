package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lucascardev/copy-and-paste-iphone/internal/clipboard"
)

type fakeClipboard struct {
	ready     bool
	readItem  clipboard.Item
	lastText  string
	lastImage []byte
	lastMime  string
	lastFile  string
}

func (f *fakeClipboard) Name() string        { return "fake" }
func (f *fakeClipboard) Ready() bool         { return f.ready }
func (f *fakeClipboard) MissingHint() string { return "fake missing" }
func (f *fakeClipboard) Read() (clipboard.Item, error) {
	return f.readItem, nil
}
func (f *fakeClipboard) WriteText(text string) error {
	f.lastText = text
	return nil
}
func (f *fakeClipboard) WriteImage(data []byte, mimeType string) error {
	f.lastImage = append([]byte(nil), data...)
	f.lastMime = mimeType
	return nil
}
func (f *fakeClipboard) WriteFile(filePath string) error {
	f.lastFile = filePath
	return nil
}

func newTestServer(t *testing.T, allowAll bool) (*Server, *fakeClipboard, string) {
	t.Helper()
	dir := t.TempDir()
	fc := &fakeClipboard{ready: true}
	srv := New(Config{
		SaveDir:     dir,
		AllowAllIPs: allowAll,
		Version:     "test",
		Clipboard:   fc,
		NotifyFunc:  func(string, string) {},
	})
	return srv, fc, dir
}

func TestIPAllowlist(t *testing.T) {
	srv, _, _ := newTestServer(t, false)
	h := srv.Handler()

	cases := []struct {
		remote string
		want   int
	}{
		{"127.0.0.1:12345", http.StatusOK},
		{"[::1]:12345", http.StatusOK},
		{"100.64.0.10:54321", http.StatusOK},
		{"100.127.255.254:54321", http.StatusOK},
		{"[fd7a:115c:a1e0::1]:54321", http.StatusOK},
		{"172.20.10.2:54321", http.StatusOK},
		{"192.168.1.50:54321", http.StatusForbidden},
		{"8.8.8.8:54321", http.StatusForbidden},
	}

	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		req.RemoteAddr = tc.remote
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("remote %s: got %d, want %d", tc.remote, rec.Code, tc.want)
		}
	}
}

func TestHealthAndPWA(t *testing.T) {
	srv, _, _ := newTestServer(t, false)
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "127.0.0.1:1111"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ClipSync") {
		t.Fatalf("GET /: code=%d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/health", nil)
	req.RemoteAddr = "127.0.0.1:1111"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var health map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatalf("invalid health JSON: %v", err)
	}
	if health["status"] != "ok" || health["clipboard_ready"] != true {
		t.Fatalf("unexpected health payload: %v", health)
	}
}

func TestPostAndGetTextAndJSON(t *testing.T) {
	srv, fc, _ := newTestServer(t, false)
	h := srv.Handler()

	// Plain text POST
	req := httptest.NewRequest(http.MethodPost, "/clip", strings.NewReader("https://example.com/test"))
	req.RemoteAddr = "100.64.1.2:4444"
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST text failed: %d %s", rec.Code, rec.Body.String())
	}
	if fc.lastText != "https://example.com/test" {
		t.Fatalf("clipboard text = %q", fc.lastText)
	}

	// JSON POST
	req = httptest.NewRequest(http.MethodPost, "/clip", strings.NewReader(`{"text":"hello json"}`))
	req.RemoteAddr = "100.64.1.2:4444"
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || fc.lastText != "hello json" {
		t.Fatalf("POST json failed: %d text=%q", rec.Code, fc.lastText)
	}

	// GET text
	fc.readItem = clipboard.Item{Kind: clipboard.KindText, Data: []byte("from pc"), MimeType: "text/plain; charset=utf-8"}
	req = httptest.NewRequest(http.MethodGet, "/clip", nil)
	req.RemoteAddr = "100.64.1.2:4444"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "from pc" {
		t.Fatalf("GET text failed: %d %q", rec.Code, rec.Body.String())
	}
}

func TestPostImageAndFileAndDownload(t *testing.T) {
	srv, fc, dir := newTestServer(t, false)
	h := srv.Handler()

	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("fake-png-data")...)
	req := httptest.NewRequest(http.MethodPost, "/clip", bytes.NewReader(pngBytes))
	req.RemoteAddr = "100.64.1.2:4444"
	req.Header.Set("X-Filename", "shot.png")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST png failed: %d %s", rec.Code, rec.Body.String())
	}
	if fc.lastMime != "image/png" || !bytes.Equal(fc.lastImage, pngBytes) {
		t.Fatalf("clipboard image mismatch: mime=%s len=%d", fc.lastMime, len(fc.lastImage))
	}
	if _, err := os.Stat(filepath.Join(dir, "shot.png")); err != nil {
		t.Fatalf("saved png not found: %v", err)
	}

	// Download via /api/files/shot.png
	req = httptest.NewRequest(http.MethodGet, "/api/files/shot.png", nil)
	req.RemoteAddr = "100.64.1.2:4444"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Fatalf("GET /api/files/shot.png failed: %d", rec.Code)
	}

	// Path traversal blocked
	req = httptest.NewRequest(http.MethodGet, "/api/files/../../etc/passwd", nil)
	req.RemoteAddr = "100.64.1.2:4444"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for traversal, got %d", rec.Code)
	}

	// Multipart PDF upload
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "report.pdf")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("%PDF-1.7 test content"))
	_ = mw.Close()

	req = httptest.NewRequest(http.MethodPost, "/clip", &buf)
	req.RemoteAddr = "100.64.1.2:4444"
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST multipart pdf failed: %d %s", rec.Code, rec.Body.String())
	}
	if filepath.Base(fc.lastFile) != "report.pdf" {
		t.Fatalf("expected clipboard file report.pdf, got %q", fc.lastFile)
	}

	// History contains our items
	req = httptest.NewRequest(http.MethodGet, "/api/history", nil)
	req.RemoteAddr = "100.64.1.2:4444"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var hist []HistoryItem
	if err := json.Unmarshal(rec.Body.Bytes(), &hist); err != nil {
		t.Fatalf("invalid history json: %v", err)
	}
	if len(hist) < 2 {
		t.Fatalf("expected >=2 history items, got %d", len(hist))
	}
}

func TestPostJPEGConvertsClipboardToPNG(t *testing.T) {
	srv, fc, dir := newTestServer(t, false)
	h := srv.Handler()

	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, nil); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/clip", bytes.NewReader(jpgBuf.Bytes()))
	req.RemoteAddr = "100.64.1.2:4444"
	req.Header.Set("X-Filename", "photo.jpg")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST jpg failed: %d %s", rec.Code, rec.Body.String())
	}
	if fc.lastMime != "image/png" {
		t.Fatalf("expected clipboard mime image/png, got %q", fc.lastMime)
	}
	if !bytes.HasPrefix(fc.lastImage, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		t.Fatalf("clipboard payload is not PNG")
	}
	if _, err := os.Stat(filepath.Join(dir, "photo.jpg")); err != nil {
		t.Fatalf("saved jpg not found: %v", err)
	}
}

func TestPostWiFi(t *testing.T) {
	dir := t.TempDir()
	fc := &fakeClipboard{ready: true}
	connected := make(chan [2]string, 1)
	srv := New(Config{
		SaveDir:      dir,
		AllowHotspot: true,
		Version:      "test",
		Clipboard:    fc,
		NotifyFunc:   func(string, string) {},
		WiFiConnectFunc: func(ssid, pass string) error {
			connected <- [2]string{ssid, pass}
			return nil
		},
	})
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodPost, "/api/wifi", strings.NewReader(`{"ssid":"WIFI:T:WPA;S:CafeNet;P:secret123;;"}`))
	req.RemoteAddr = "10.42.0.55:1234"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/wifi failed: %d %s", rec.Code, rec.Body.String())
	}
	got := <-connected
	if got[0] != "CafeNet" || got[1] != "secret123" {
		t.Fatalf("got wifi %v, want [CafeNet secret123]", got)
	}
}
