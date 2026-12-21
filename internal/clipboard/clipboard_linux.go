//go:build linux

package clipboard

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type linuxMode int

const (
	modeWayland linuxMode = iota
	modeXclip
	modeXsel
	modeNone
)

type linuxBackend struct {
	mode linuxMode
}

func New() Backend {
	env := linuxEnv()
	hasWaylandDisplay := envGet(env, "WAYLAND_DISPLAY") != ""
	hasXDisplay := envGet(env, "DISPLAY") != ""

	hasWlCopy := hasBin("wl-copy") && hasBin("wl-paste")
	hasXclip := hasBin("xclip")
	hasXsel := hasBin("xsel")

	if hasWaylandDisplay && hasWlCopy {
		return &linuxBackend{mode: modeWayland}
	}
	if hasXDisplay && hasXclip {
		return &linuxBackend{mode: modeXclip}
	}
	if hasXDisplay && hasXsel {
		return &linuxBackend{mode: modeXsel}
	}
	if hasWlCopy {
		return &linuxBackend{mode: modeWayland}
	}
	if hasXclip {
		return &linuxBackend{mode: modeXclip}
	}
	if hasXsel {
		return &linuxBackend{mode: modeXsel}
	}
	return &linuxBackend{mode: modeNone}
}

func (b *linuxBackend) Name() string {
	switch b.mode {
	case modeWayland:
		return "wayland (wl-clipboard)"
	case modeXclip:
		return "x11 (xclip)"
	case modeXsel:
		return "x11 (xsel)"
	default:
		return "none"
	}
}

func (b *linuxBackend) Ready() bool {
	return b.mode != modeNone
}

func (b *linuxBackend) MissingHint() string {
	env := linuxEnv()
	if envGet(env, "WAYLAND_DISPLAY") != "" {
		return "wl-clipboard not installed (install wl-clipboard via apt/dnf/pacman)"
	}
	return "clipboard tool not installed (install wl-clipboard for Wayland or xclip for X11)"
}

func (b *linuxBackend) Read() (Item, error) {
	switch b.mode {
	case modeWayland:
		return b.readWayland()
	case modeXclip:
		return b.readXclip()
	case modeXsel:
		return b.readXsel()
	default:
		return Item{}, fmt.Errorf("%s", b.MissingHint())
	}
}

func (b *linuxBackend) WriteText(text string) error {
	switch b.mode {
	case modeWayland:
		return runCopyCmd(linuxEnv(), []byte(text), "wl-copy", "--type", "text/plain;charset=utf-8")
	case modeXclip:
		return runCopyCmd(linuxEnv(), []byte(text), "xclip", "-selection", "clipboard", "-t", "UTF8_STRING", "-i")
	case modeXsel:
		return runCopyCmd(linuxEnv(), []byte(text), "xsel", "--clipboard", "--input")
	default:
		return fmt.Errorf("%s", b.MissingHint())
	}
}

func (b *linuxBackend) WriteImage(data []byte, mimeType string) error {
	switch b.mode {
	case modeWayland:
		return runCopyCmd(linuxEnv(), data, "wl-copy", "--type", mimeType)
	case modeXclip:
		return runCopyCmd(linuxEnv(), data, "xclip", "-selection", "clipboard", "-t", mimeType, "-i")
	case modeXsel:
		// xsel only supports text; file is already saved to SAVE_DIR.
		return nil
	default:
		return fmt.Errorf("%s", b.MissingHint())
	}
}

func (b *linuxBackend) WriteFile(filePath string) error {
	u := (&url.URL{Scheme: "file", Path: filePath}).String() + "\n"
	switch b.mode {
	case modeWayland:
		return runCopyCmd(linuxEnv(), []byte(u), "wl-copy", "--type", "text/uri-list")
	case modeXclip:
		return runCopyCmd(linuxEnv(), []byte(u), "xclip", "-selection", "clipboard", "-t", "text/uri-list", "-i")
	case modeXsel:
		return runCopyCmd(linuxEnv(), []byte(filePath), "xsel", "--clipboard", "--input")
	default:
		return fmt.Errorf("%s", b.MissingHint())
	}
}

func (b *linuxBackend) readWayland() (Item, error) {
	env := linuxEnv()
	out, err := runPasteCmd(env, 5*time.Second, "wl-paste", "--list-types")
	if err != nil {
		return Item{Kind: KindEmpty}, nil
	}
	types := parseLines(string(out))
	if len(types) == 0 {
		return Item{Kind: KindEmpty}, nil
	}

	// 1. Copied local file
	if contains(types, "text/uri-list") || contains(types, "x-special/gnome-copied-files") {
		uriType := "text/uri-list"
		if !contains(types, uriType) {
			uriType = "x-special/gnome-copied-files"
		}
		if raw, err := runPasteCmd(env, 10*time.Second, "wl-paste", "--type", uriType); err == nil {
			if item, ok := readFirstFileURI(string(raw)); ok {
				return item, nil
			}
		}
	}

	// 2. Image in clipboard
	for _, img := range imageTypes {
		if contains(types, img.mime) {
			data, err := runPasteCmd(env, 15*time.Second, "wl-paste", "--type", img.mime)
			if err != nil {
				return Item{}, err
			}
			return Item{
				Kind:     KindImage,
				Data:     data,
				MimeType: img.mime,
				Filename: "clipboard" + img.ext,
			}, nil
		}
	}

	// 3. Text in clipboard
	args := []string{"--no-newline"}
	if contains(types, "text/plain;charset=utf-8") {
		args = append(args, "--type", "text/plain;charset=utf-8")
	}
	data, err := runPasteCmd(env, 10*time.Second, "wl-paste", args...)
	if err != nil {
		return Item{}, err
	}
	return Item{
		Kind:     KindText,
		Data:     data,
		MimeType: "text/plain; charset=utf-8",
	}, nil
}

func (b *linuxBackend) readXclip() (Item, error) {
	env := linuxEnv()
	out, err := runPasteCmd(env, 5*time.Second, "xclip", "-selection", "clipboard", "-t", "TARGETS", "-o")
	if err != nil {
		return Item{Kind: KindEmpty}, nil
	}
	types := parseLines(string(out))
	if len(types) == 0 {
		return Item{Kind: KindEmpty}, nil
	}

	if contains(types, "text/uri-list") || contains(types, "x-special/gnome-copied-files") {
		uriType := "text/uri-list"
		if !contains(types, uriType) {
			uriType = "x-special/gnome-copied-files"
		}
		if raw, err := runPasteCmd(env, 10*time.Second, "xclip", "-selection", "clipboard", "-t", uriType, "-o"); err == nil {
			if item, ok := readFirstFileURI(string(raw)); ok {
				return item, nil
			}
		}
	}

	for _, img := range imageTypes {
		if contains(types, img.mime) {
			data, err := runPasteCmd(env, 15*time.Second, "xclip", "-selection", "clipboard", "-t", img.mime, "-o")
			if err != nil {
				return Item{}, err
			}
			return Item{
				Kind:     KindImage,
				Data:     data,
				MimeType: img.mime,
				Filename: "clipboard" + img.ext,
			}, nil
		}
	}

	args := []string{"-selection", "clipboard", "-o"}
	if contains(types, "UTF8_STRING") {
		args = []string{"-selection", "clipboard", "-t", "UTF8_STRING", "-o"}
	}
	data, err := runPasteCmd(env, 10*time.Second, "xclip", args...)
	if err != nil {
		return Item{}, err
	}
	return Item{
		Kind:     KindText,
		Data:     data,
		MimeType: "text/plain; charset=utf-8",
	}, nil
}

func (b *linuxBackend) readXsel() (Item, error) {
	data, err := runPasteCmd(linuxEnv(), 10*time.Second, "xsel", "--clipboard", "--output")
	if err != nil {
		return Item{Kind: KindEmpty}, nil
	}
	return Item{
		Kind:     KindText,
		Data:     data,
		MimeType: "text/plain; charset=utf-8",
	}, nil
}

var imageTypes = []struct {
	mime string
	ext  string
}{
	{"image/png", ".png"},
	{"image/jpeg", ".jpg"},
	{"image/webp", ".webp"},
	{"image/gif", ".gif"},
}

func readFirstFileURI(raw string) (Item, bool) {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "file://") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil {
			continue
		}
		p, err := url.PathUnescape(u.Path)
		if err != nil {
			p = u.Path
		}
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		name := filepath.Base(p)
		mt := mime.TypeByExtension(filepath.Ext(name))
		if mt == "" {
			mt = "application/octet-stream"
		}
		return Item{
			Kind:     KindFile,
			Data:     data,
			MimeType: mt,
			Filename: name,
		}, true
	}
	return Item{}, false
}

func runPasteCmd(env []string, timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s: %s", name, msg)
	}
	return stdout.Bytes(), nil
}

func runCopyCmd(env []string, data []byte, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	// Keep stdout/stderr attached to /dev/null so backgrounded wl-copy/xclip processes do not block Wait.
	cmd.Stdout = nil
	cmd.Stderr = nil
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_, writeErr := stdin.Write(data)
	_ = stdin.Close()
	waitErr := cmd.Wait()
	if writeErr != nil {
		return writeErr
	}
	return waitErr
}

func linuxEnv() []string {
	env := os.Environ()
	uid := os.Getuid()
	runtimeDir := envGet(env, "XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = fmt.Sprintf("/run/user/%d", uid)
		env = envSet(env, "XDG_RUNTIME_DIR", runtimeDir)
	}
	if envGet(env, "WAYLAND_DISPLAY") == "" {
		matches, _ := filepath.Glob(filepath.Join(runtimeDir, "wayland-*"))
		var sockets []string
		for _, m := range matches {
			if !strings.HasSuffix(m, ".lock") {
				sockets = append(sockets, filepath.Base(m))
			}
		}
		sort.Strings(sockets)
		if len(sockets) > 0 {
			env = envSet(env, "WAYLAND_DISPLAY", sockets[0])
		}
	}
	return env
}

func envGet(env []string, key string) string {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return kv[len(prefix):]
		}
	}
	return ""
}

func envSet(env []string, key, val string) []string {
	prefix := key + "="
	for i, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			env[i] = prefix + val
			return env
		}
	}
	return append(env, prefix+val)
}

func hasBin(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func parseLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func contains(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}
