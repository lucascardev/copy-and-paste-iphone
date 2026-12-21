//go:build darwin

package clipboard

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type darwinBackend struct{}

func New() Backend {
	return &darwinBackend{}
}

func (b *darwinBackend) Name() string {
	return "macos (NSPasteboard)"
}

func (b *darwinBackend) Ready() bool {
	_, err := exec.LookPath("pbcopy")
	return err == nil
}

func (b *darwinBackend) MissingHint() string {
	return "pbcopy/pbpaste not found"
}

func (b *darwinBackend) Read() (Item, error) {
	// 1. Check for copied file URL in macOS pasteboard via JXA
	if filePath, err := readMacPasteboardFile(); err == nil && filePath != "" {
		if info, statErr := os.Stat(filePath); statErr == nil && !info.IsDir() {
			if data, readErr := os.ReadFile(filePath); readErr == nil {
				name := filepath.Base(filePath)
				mt := mime.TypeByExtension(filepath.Ext(name))
				if mt == "" {
					mt = "application/octet-stream"
				}
				return Item{
					Kind:     KindFile,
					Data:     data,
					MimeType: mt,
					Filename: name,
				}, nil
			}
		}
	}

	// 2. Check for image in macOS pasteboard via JXA
	if imgData, err := readMacPasteboardPNG(); err == nil && len(imgData) > 0 {
		return Item{
			Kind:     KindImage,
			Data:     imgData,
			MimeType: "image/png",
			Filename: "clipboard.png",
		}, nil
	}

	// 3. Fallback to UTF-8 text via pbpaste
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pbpaste")
	cmd.Env = append(os.Environ(), "LANG=en_US.UTF-8")
	out, err := cmd.Output()
	if err != nil {
		return Item{Kind: KindEmpty}, nil
	}
	if len(out) == 0 {
		return Item{Kind: KindEmpty}, nil
	}
	return Item{
		Kind:     KindText,
		Data:     out,
		MimeType: "text/plain; charset=utf-8",
	}, nil
}

func (b *darwinBackend) WriteText(text string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pbcopy")
	cmd.Env = append(os.Environ(), "LANG=en_US.UTF-8")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

func (b *darwinBackend) WriteImage(data []byte, _ string) error {
	tmp, err := os.CreateTemp("", "clipsync-*.img")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	_ = tmp.Close()

	script := `
ObjC.import('AppKit');
function run(argv) {
  var img = $.NSImage.alloc.initWithContentsOfFile($(argv[0]));
  if (!img || img.isNil()) { throw new Error("failed to decode image"); }
  var pb = $.NSPasteboard.generalPasteboard;
  pb.clearContents;
  pb.writeObjects($.NSArray.arrayWithObject(img));
}
`
	return runJXA(script, tmpPath)
}

func (b *darwinBackend) WriteFile(filePath string) error {
	script := `
ObjC.import('AppKit');
function run(argv) {
  var url = $.NSURL.fileURLWithPath($(argv[0]));
  var pb = $.NSPasteboard.generalPasteboard;
  pb.clearContents;
  pb.writeObjects($.NSArray.arrayWithObject(url));
}
`
	return runJXA(script, filePath)
}

func readMacPasteboardFile() (string, error) {
	script := `
ObjC.import('AppKit');
function run() {
  var pb = $.NSPasteboard.generalPasteboard;
  var urlStr = pb.stringForType($.NSPasteboardTypeFileURL);
  if (!urlStr || urlStr.isNil()) return "";
  var url = $.NSURL.URLWithString(urlStr);
  if (!url || url.isNil()) return "";
  return ObjC.unwrap(url.path) || "";
}
`
	out, err := runJXAOutput(script)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func readMacPasteboardPNG() ([]byte, error) {
	tmp, err := os.CreateTemp("", "clipsync-read-*.png")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	script := `
ObjC.import('AppKit');
function run(argv) {
  var pb = $.NSPasteboard.generalPasteboard;
  var data = pb.dataForType($.NSPasteboardTypePNG);
  if (data && !data.isNil()) {
    data.writeToFileAtomically($(argv[0]), true);
    return "ok";
  }
  var tiff = pb.dataForType($.NSPasteboardTypeTIFF);
  if (tiff && !tiff.isNil()) {
    var rep = $.NSBitmapImageRep.imageRepWithData(tiff);
    if (rep && !rep.isNil()) {
      var png = rep.representationUsingTypeProperties($.NSBitmapImageFileTypePNG, $({}));
      if (png && !png.isNil()) {
        png.writeToFileAtomically($(argv[0]), true);
        return "ok";
      }
    }
  }
  return "";
}
`
	out, err := runJXAOutput(script, tmpPath)
	if err != nil || strings.TrimSpace(out) != "ok" {
		return nil, fmt.Errorf("no image in pasteboard")
	}
	return os.ReadFile(tmpPath)
}

func runJXA(script string, args ...string) error {
	_, err := runJXAOutput(script, args...)
	return err
}

func runJXAOutput(script string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmdArgs := append([]string{"-l", "JavaScript", "-e", script, "--"}, args...)
	cmd := exec.CommandContext(ctx, "osascript", cmdArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("osascript: %s", strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
