//go:build windows

package clipboard

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
)

type windowsBackend struct{}

func New() Backend {
	return &windowsBackend{}
}

func (b *windowsBackend) Name() string {
	return "windows (Clipboard)"
}

func (b *windowsBackend) Ready() bool {
	_, err := exec.LookPath("powershell.exe")
	return err == nil
}

func (b *windowsBackend) MissingHint() string {
	return "powershell.exe not found in PATH"
}

func (b *windowsBackend) Read() (Item, error) {
	tmpImg, err := os.CreateTemp("", "clipsync-win-*.png")
	if err != nil {
		return Item{}, err
	}
	tmpPath := tmpImg.Name()
	_ = tmpImg.Close()
	defer os.Remove(tmpPath)

	ps := fmt.Sprintf(`
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
if ([System.Windows.Forms.Clipboard]::ContainsFileDropList()) {
  $files = [System.Windows.Forms.Clipboard]::GetFileDropList()
  if ($files.Count -gt 0) {
    Write-Output ("FILE:" + $files[0])
    exit 0
  }
}
if ([System.Windows.Forms.Clipboard]::ContainsImage()) {
  $img = [System.Windows.Forms.Clipboard]::GetImage()
  if ($null -ne $img) {
    $img.Save(%q, [System.Drawing.Imaging.ImageFormat]::Png)
    Write-Output "IMAGE"
    exit 0
  }
}
if ([System.Windows.Forms.Clipboard]::ContainsText()) {
  $t = [System.Windows.Forms.Clipboard]::GetText()
  $b64 = [Convert]::ToBase64String([System.Text.Encoding]::UTF8.GetBytes($t))
  Write-Output ("TEXT:" + $b64)
  exit 0
}
Write-Output "EMPTY"
`, tmpPath)

	out, err := runPowerShell(ps, 15*time.Second)
	if err != nil {
		return Item{}, err
	}
	out = strings.TrimSpace(out)
	switch {
	case strings.HasPrefix(out, "FILE:"):
		p := strings.TrimPrefix(out, "FILE:")
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			return Item{Kind: KindEmpty}, nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return Item{}, err
		}
		name := filepath.Base(p)
		mt := mime.TypeByExtension(filepath.Ext(name))
		if mt == "" {
			mt = "application/octet-stream"
		}
		return Item{Kind: KindFile, Data: data, MimeType: mt, Filename: name}, nil

	case out == "IMAGE":
		data, err := os.ReadFile(tmpPath)
		if err != nil {
			return Item{}, err
		}
		return Item{Kind: KindImage, Data: data, MimeType: "image/png", Filename: "clipboard.png"}, nil

	case strings.HasPrefix(out, "TEXT:"):
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(out, "TEXT:"))
		if err != nil {
			return Item{}, err
		}
		return Item{Kind: KindText, Data: raw, MimeType: "text/plain; charset=utf-8"}, nil

	default:
		return Item{Kind: KindEmpty}, nil
	}
}

func (b *windowsBackend) WriteText(text string) error {
	b64 := base64.StdEncoding.EncodeToString([]byte(text))
	ps := fmt.Sprintf(`
Add-Type -AssemblyName System.Windows.Forms
$bytes = [Convert]::FromBase64String(%q)
$str = [System.Text.Encoding]::UTF8.GetString($bytes)
[System.Windows.Forms.Clipboard]::SetText($str)
`, b64)
	_, err := runPowerShell(ps, 10*time.Second)
	return err
}

func (b *windowsBackend) WriteImage(data []byte, _ string) error {
	tmp, err := os.CreateTemp("", "clipsync-win-in-*.img")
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

	ps := fmt.Sprintf(`
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$img = [System.Drawing.Image]::FromFile(%q)
[System.Windows.Forms.Clipboard]::SetImage($img)
$img.Dispose()
`, tmpPath)
	_, err = runPowerShell(ps, 10*time.Second)
	return err
}

func (b *windowsBackend) WriteFile(filePath string) error {
	ps := fmt.Sprintf(`
Add-Type -AssemblyName System.Windows.Forms
$col = New-Object System.Collections.Specialized.StringCollection
[void]$col.Add(%q)
[System.Windows.Forms.Clipboard]::SetFileDropList($col)
`, filePath)
	_, err := runPowerShell(ps, 10*time.Second)
	return err
}

func runPowerShell(script string, timeout time.Duration) (string, error) {
	encoded := encodeUTF16LEBase64(script)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(
		ctx,
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-STA",
		"-EncodedCommand",
		encoded,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("powershell: %s", msg)
	}
	return stdout.String(), nil
}

func encodeUTF16LEBase64(s string) string {
	u16 := utf16.Encode([]rune(s))
	buf := make([]byte, len(u16)*2)
	for i, v := range u16 {
		buf[i*2] = byte(v)
		buf[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}
