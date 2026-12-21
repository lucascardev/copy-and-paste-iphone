package server

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"time"
)

// toPNGForClipboard converts JPEG/GIF to PNG in pure Go so pasting works in all desktop apps.
// For HEIC/HEIF, it attempts conversion via available OS tools (sips, heif-convert, magick, convert, ffmpeg).
// Returns (pngBytes, converted, err).
func convertToPNG(data []byte, mimeType string) ([]byte, bool, error) {
	switch mimeType {
	case "image/png":
		return data, false, nil

	case "image/jpeg", "image/gif":
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, false, err
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return nil, false, err
		}
		return buf.Bytes(), true, nil

	case "image/heic", "image/heif":
		pngBytes, err := convertHEICToPNG(data)
		if err != nil {
			return nil, false, err
		}
		return pngBytes, true, nil

	default:
		return nil, false, nil
	}
}

func convertHEICToPNG(data []byte) ([]byte, error) {
	tmpIn, err := os.CreateTemp("", "clipsync-in-*.heic")
	if err != nil {
		return nil, err
	}
	inPath := tmpIn.Name()
	defer os.Remove(inPath)
	if _, err := tmpIn.Write(data); err != nil {
		_ = tmpIn.Close()
		return nil, err
	}
	_ = tmpIn.Close()

	tmpOut, err := os.CreateTemp("", "clipsync-out-*.png")
	if err != nil {
		return nil, err
	}
	outPath := tmpOut.Name()
	_ = tmpOut.Close()
	defer os.Remove(outPath)

	type toolCmd struct {
		bin  string
		args []string
	}
	candidates := []toolCmd{
		{"sips", []string{"-s", "format", "png", inPath, "--out", outPath}},
		{"heif-convert", []string{inPath, outPath}},
		{"magick", []string{inPath, outPath}},
		{"convert", []string{inPath, outPath}},
		{"ffmpeg", []string{"-y", "-loglevel", "error", "-i", inPath, outPath}},
		{"python3", []string{"-c", "import sys,gi; gi.require_version('GdkPixbuf','2.0'); from gi.repository import GdkPixbuf; GdkPixbuf.Pixbuf.new_from_file(sys.argv[1]).savev(sys.argv[2],'png',[],[])", inPath, outPath}},
	}

	var lastErr error
	for _, c := range candidates {
		if _, err := exec.LookPath(c.bin); err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		cmd := exec.CommandContext(ctx, c.bin, c.args...)
		out, err := cmd.CombinedOutput()
		cancel()
		if err == nil {
			if pngBytes, readErr := os.ReadFile(outPath); readErr == nil && len(pngBytes) > 0 {
				return pngBytes, nil
			}
		} else {
			lastErr = fmt.Errorf("%s: %v (%s)", c.bin, err, bytes.TrimSpace(out))
		}
	}

	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("no HEIC converter installed (install libheif-examples or imagemagick)")
}
